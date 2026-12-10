export function safeBigInt(value?: string | number | bigint | null): bigint | undefined {
  if (typeof value === 'bigint') return value;
  if (typeof value === 'number') return Number.isSafeInteger(value) ? BigInt(value) : undefined;
  if (typeof value === 'string' && /^-?\d+$/.test(value)) return BigInt(value);
  return undefined;
}

export function formatCount(
  formatter: Intl.NumberFormat,
  value?: string | number | bigint | null,
  fallback = '—',
): string {
  const count = safeBigInt(value);
  return count === undefined ? fallback : formatter.format(count);
}
