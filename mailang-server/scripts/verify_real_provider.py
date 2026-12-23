"""Verify the real-provider path end to end against DashScope (OpenAI-compatible).

- reads DASHSCOPE_API_KEY from the environment (never printed)
- creates a model config through the public API (server encrypts it)
- runs the connectivity test
- streams a real chat completion through the AI Gateway + SSE
- prints event counts, model name, token usage and the answer
"""

import json
import os
import urllib.request

BASE = "http://127.0.0.1:8787/api/v1"
# dev 模式同样强制鉴权；后端未显式配置时使用固定开发令牌。
AUTH = os.environ.get("MAILANG_AUTH_TOKEN", "mailang-dev-token")
KEY = os.environ["DASHSCOPE_API_KEY"]


def call(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(
        BASE + path, data=data, method=method, headers={"Content-Type": "application/json", "Authorization": f"Bearer {AUTH}"}
    )
    with urllib.request.urlopen(req, timeout=60) as resp:
        return json.loads(resp.read())


providers = call("GET", "/providers")["data"]
pid = next(p["id"] for p in providers if p["name"] == "OpenAI 兼容")

existing = [c for c in call("GET", "/model-configs")["data"] if c["display_name"].startswith("Qwen Plus")]
if existing:
    cfg = existing[0]
    print("reuse config:", cfg["id"], cfg["display_name"])
else:
    cfg = call(
        "POST",
        "/model-configs",
        {
            "provider_id": pid,
            "model_code": "qwen-plus",
            "display_name": "Qwen Plus（DashScope）",
            "base_url": "https://dashscope.aliyuncs.com/compatible-mode/v1",
            "api_key": KEY,
            "temperature": 0.3,
            "max_tokens": 512,
            "is_default": False,
            "enabled": True,
        },
    )["data"]
    print("created config:", cfg["id"], cfg["display_name"])

print("key stored encrypted:", cfg["api_key_set"], "| hint:", cfg["api_key_hint"])

test = call("POST", f"/model-configs/{cfg['id']}/test")
print("connectivity test:", test["data"])

bots = call("GET", "/bots")["data"]["items"]
bot = next(b for b in bots if b["name"] == "技术分析专家")
conv = call("POST", "/conversations", {"bot_id": bot["id"]})["data"]

body = json.dumps(
    {
        "content": "用一句话回答：Go 里多个 defer 的执行顺序是什么？",
        "model_config_id": cfg["id"],
    }
).encode()
req = urllib.request.Request(
    BASE + f"/conversations/{conv['id']}/messages/stream",
    data=body,
    method="POST",
    headers={
            "Content-Type": "application/json",
            "Accept": "text/event-stream",
            "Authorization": f"Bearer {AUTH}",
        },
)

counts = {}
answer = ""
usage = None
model_name = None
status = None
current = ""

with urllib.request.urlopen(req, timeout=180) as resp:
    for raw in resp:
        line = raw.decode().strip()
        if line.startswith("event:"):
            current = line[6:].strip()
            counts[current] = counts.get(current, 0) + 1
        elif line.startswith("data:"):
            try:
                d = json.loads(line[5:].strip())
            except json.JSONDecodeError:
                continue
            if current == "content_delta":
                answer += d.get("text", "")
            elif current == "usage":
                usage = d
            elif current == "message_complete":
                status = d.get("status")
            elif current == "run_started":
                model_name = d["assistant_message"].get("model_name")
            elif current == "error":
                print("ERROR EVENT:", d)

print("events:", counts)
print("model:", model_name, "| status:", status)
print("usage:", usage)
print("answer:", answer[:400].replace("\n", " "))

msgs = call("GET", f"/conversations/{conv['id']}/messages")["data"]["items"]
for m in msgs:
    print(
        "persisted:",
        m["role"],
        m["status"],
        "parts=",
        [(p["part_type"], len(p["content"])) for p in m["parts"]],
        "tokens=",
        (m["token_usage"] or {}).get("total_tokens"),
    )
print("conversation_id:", conv["id"])
