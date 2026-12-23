"""Process-level smoke test for the P0 fixes.

1. SSE streams complete text (no dropped deltas under backpressure)
2. Soft-deleted Bot keeps its conversations readable via the snapshot
3. Temp artefacts are cleaned up
"""

import json
import os
import urllib.request

BASE = "http://127.0.0.1:8787/api/v1"
# dev 模式同样强制鉴权；后端未显式配置时使用固定开发令牌。
AUTH = os.environ.get("MAILANG_AUTH_TOKEN", "mailang-dev-token")
HEADERS = {"Content-Type": "application/json", "Authorization": f"Bearer {AUTH}"}
SSE_HEADERS = {**HEADERS, "Accept": "text/event-stream"}


def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        BASE + path, data=data, method=method, headers=HEADERS
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.loads(resp.read())["data"]


def stream(conv_id, content, model_config_id=None):
    payload = {"content": content}
    if model_config_id:
        payload["model_config_id"] = model_config_id
    req = urllib.request.Request(
        BASE + f"/conversations/{conv_id}/messages/stream",
        data=json.dumps(payload).encode(),
        method="POST",
        headers=SSE_HEADERS,
    )
    text, events, status = "", {}, None
    message_id = None
    current = ""
    with urllib.request.urlopen(req, timeout=120) as resp:
        for raw in resp:
            line = raw.decode().strip()
            if line.startswith("event:"):
                current = line[6:].strip()
                events[current] = events.get(current, 0) + 1
            elif line.startswith("data:"):
                try:
                    d = json.loads(line[5:].strip())
                except json.JSONDecodeError:
                    continue
                if current == "content_delta":
                    text += d.get("text", "")
                elif current == "message_complete":
                    status = d.get("status")
                    message_id = d.get("message_id")
    return text, events, status, message_id


print("== 1. SSE 流式完整性 ==")
# 自己建一条会话并用演示模型，而不是复用「最近一条会话」——
# 最近一条可能绑着外部供应商（如账户欠费的 Qwen），失败原因与被测代码无关。
bots = call("GET", "/bots")["items"]
bot = bots[0]
configs = call("GET", "/model-configs")
demo = next((c for c in configs if c.get("category", "chat") == "chat" and not c["api_key_set"]), None)
if demo is None:
    demo = next(c for c in configs if c.get("category", "chat") == "chat")
conv = call("POST", "/conversations", {"bot_id": bot["id"]})
text, events, status, message_id = stream(conv["id"], "冒烟测试：请给一段带代码块的回答", demo["id"])
print("events:", events)
print("status:", status, "| chars:", len(text))
assert status == "completed", status
assert events.get("content_delta", 0) > 50, events
assert "```go" in text, "code fence missing -> deltas were lost"

# 落库内容必须与流式收到的完全一致
msgs = call("GET", f"/conversations/{conv['id']}/messages?limit=20")["items"]
# 按 message_complete 返回的 id 精确定位，而不是假设列表最后一条就是它
last = next(m for m in msgs if m["id"] == message_id)
stored = "".join(p["content"] for p in last["parts"] if p["part_type"] == "text")
print("stored chars:", len(stored), "| equal:", stored == text)
assert stored == text, "persisted text differs from streamed text"

print("\n== 2. 软删除 Bot 后会话仍可读 ==")
ws = call("GET", "/session")["workspace"]
bot = call(
    "POST",
    "/bots",
    {"name": "冒烟临时 Bot", "avatar": "🧪", "description": "smoke"},
)
conv2 = call("POST", "/conversations", {"bot_id": bot["id"]})
print("created bot:", bot["id"][:8], "| conv:", conv2["id"][:8], "| snapshot:", conv2["bot_name"])

call("DELETE", f"/bots/{bot['id']}")
try:
    call("GET", f"/bots/{bot['id']}")
    raise SystemExit("FAIL: deleted bot is still readable")
except urllib.error.HTTPError as e:
    print("deleted bot lookup ->", e.code)

after = call("GET", f"/conversations/{conv2['id']}")
print("conversation bot_name after delete:", after["bot_name"], "| avatar:", after["bot_avatar"])
assert after["bot_name"] == "冒烟临时 Bot", after
assert after["bot_avatar"] == "🧪", after

# 清理
call("DELETE", f"/conversations/{conv2['id']}")
call("DELETE", f"/conversations/{conv['id']}")
print("\ncleaned up temp bot conversation and smoke conversation")
print("\nALL SMOKE CHECKS PASSED")
