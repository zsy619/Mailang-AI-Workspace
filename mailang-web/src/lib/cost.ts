/** 成本展示：后端以整数微元（1e-6 元）存快照，这里只负责格式化成人民币。 */

/** 价格未知（0）时不要显示 ¥0.00，那会让人误以为免费。 */
export function formatCost(micros: number | null | undefined, priced = true): string {
  if (!micros || micros <= 0) return priced ? '¥0.0000' : '未定价'
  const yuan = micros / 1_000_000
  if (yuan < 0.0001) return '<¥0.0001'
  if (yuan < 1) return `¥${yuan.toFixed(4)}`
  return `¥${yuan.toFixed(2)}`
}

/** 模型是否配置了单价（两列任一非 0 即视为已定价）。 */
export function isPriced(input?: number | null, output?: number | null): boolean {
  return (input ?? 0) > 0 || (output ?? 0) > 0
}

/** 单价展示：元 / 百万 token。 */
export function formatUnitPrice(value?: number | null): string {
  const price = value ?? 0
  if (price <= 0) return '—'
  return `¥${price % 1 === 0 ? price.toFixed(0) : price.toFixed(1)}`
}

/** 会话累计成本的紧凑写法，用于头部摘要。 */
export function formatCostCompact(micros: number | null | undefined): string {
  if (!micros || micros <= 0) return '¥0'
  const yuan = micros / 1_000_000
  if (yuan < 0.01) return '<¥0.01'
  if (yuan < 1) return `¥${yuan.toFixed(2)}`
  if (yuan < 100) return `¥${yuan.toFixed(2)}`
  return `¥${Math.round(yuan)}`
}
