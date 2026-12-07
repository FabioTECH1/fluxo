function isCPUCount(count: unknown): count is number {
  return typeof count === 'number' && Number.isInteger(count) && count > 0;
}

export function cpuCapacityLabel(count: unknown): string {
  if (!isCPUCount(count)) return '';
  return `${count} logical ${count === 1 ? 'CPU' : 'CPUs'}`;
}

export function cpuLoadPercent(load: string | undefined, count: unknown): number {
  const average = Number.parseFloat(load || '');
  if (!Number.isFinite(average) || average <= 0) return 0;

  // Keep the existing scale for responses from older panels without a CPU count.
  const capacity = isCPUCount(count) ? count : 4;
  return Math.min(Math.round(average / capacity * 100), 100);
}
