# 完整回归报告 · 2026-12-23

覆盖：后端单测（无缓存）、竞态检测、前端类型与构建、空库迁移、旧库升级、接口巡检、全链路业务冒烟。

---

## 1. 后端

| 项目 | 命令 | 结果 |
| --- | --- | --- |
| 静态检查 | `go vet ./...` | ✅ 无输出 |
| 全量单测（无缓存） | `go test ./... -count=1` | ✅ 10/10 包通过 |
| 竞态检测 | `go test -race ./modules/chat ./modules/conversation ./platform/ratelimit` | ✅ 无 DATA RACE |

单测包：config、bot、chat、conversation、gateway、models、workspace、database、ratelimit、router。

## 2. 前端

| 项目 | 结果 |
| --- | --- |
| `pnpm typecheck` | ✅ 无错误 |
| `pnpm build` | ✅ 构建成功（1.09s） |

## 3. 迁移演练

### 空库（全新安装）

```text
schema_migrations 最大版本 = 8
表数量 = 13
种子：bots=3 / convs=3 / msgs=6
启动正常（:8899）
```

### 旧库升级（模拟 v5 + 遗留软删 Bot）

构造：把空库降级到版本 5，并手工插入一条带 `deleted_at` 的 Bot 行。

```text
演练前：版本 5，软删 Bot 行 = 1
演练后：版本 8
  · 遗留软删 Bot 已清理（0 行）
  · 正常 Bot 保留 3 个
  · ai_run 观测列 3/3、ai_message 审核列 2/2 均已补齐
```

这一步专门验证了迁移 7 的列存在性判断——它必须同时兼容「老库有 deleted_at」和「新库没这列」。

## 4. 接口巡检

| 接口 | 状态 |
| --- | --- |
| `/healthz` | 200 |
| `/session`、`/bootstrap`、`/me`、`/workspaces` | 200 |
| `/providers`、`/models`、`/model-configs` | 200 |
| `/bots`、`/contacts`、`/conversations`、`/skills` | 200 |
| `/reviews/pending`、`/conversations/deleted` | 200 |
| 无令牌访问 `/bootstrap` | 401（鉴权生效） |

## 5. 全链路业务冒烟

```text
1) 建会话                                    OK
2) SSE 事件                                   run_started / message_start / thinking_delta /
                                              content_delta / usage / message_complete / done
3) 流式内容                                  503 字符，status=completed
4) 落库结构                                  user text=9；assistant thinking=14 + text=497
5) 运行记录                                  status=completed, tokens=261, 2748ms
6) 审核非法值                                code 40001（被拒）
7) 软删 → 回收站 → 恢复 → 彻底删除            全部正常
```

> 第 4 步第一次看像是「assistant 只有 14 字符」，其实那是我按 `parts[0]` 取值——`parts[0]` 是 thinking part。按 `part_type` 分开看，文本是 497 字符，结构正确。**这不是 bug，是检查脚本的取值假设错了**，已复核修正。

## 6. 发现的问题：11 条孤儿 run

```text
total_runs = 11，orphan_runs = 11（100%）
```

全部指向已不存在的会话，状态含 cancelled / failed / completed，时间集中在今天早上的测试期。

原因：**在软删除与净化逻辑上线之前**，删除会话是硬删除且不清 `ai_run`，于是留下孤儿。现在的 `Purge` / `PurgeAll` 都会连带删 run，不会再产生新的孤儿。

**这批历史孤儿我没有自动清理**——属于数据修复，且与下一步「保留期清理任务」是同一类工作。建议一并处理（见下）。

## 7. 数据状态

```text
bots=3（均为种子） / live=3（均为种子会话） / trash=0 / msgs=6 / runs=11 / schema=8
```

## 8. 回归结论

**功能通过，无回归。** 唯一待办是 11 条历史孤儿 run，属数据清洁问题，不影响功能。

建议下一步做「保留期清理任务」时一并包含：清理孤儿 run（`conversation_id` 不存在的记录）。
