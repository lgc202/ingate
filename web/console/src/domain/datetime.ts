export function toLocalDateTimeInput(value?: string | null): string {
  if (!value) return '';
  const date = new Date(value);
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60_000);
  return Number.isFinite(local.getTime()) ? local.toISOString().slice(0, 16) : '';
}

export function safeFormatDate(
  formatter: Intl.DateTimeFormat,
  value: string | number | Date | undefined,
  fallback = '—',
): string {
  const date = typeof value === 'string' || typeof value === 'number' ? new Date(value) : value;
  if (!(date instanceof Date)) return fallback;
  return Number.isFinite(date.getTime()) ? formatter.format(date) : fallback;
}
