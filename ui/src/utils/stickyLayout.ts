// Leave a gap below the header and any pinned page tabs.
export function stickyGeometry(width: number, height: number, pinnedHeight: number, content: number, minWidth = 768, scrollable = false) {
  const top = Math.ceil(Math.max(0, pinnedHeight)) + 16;
  const available = Math.max(0, height - top - 16);
  return { top, available, active: width >= minWidth && available >= 160 && (scrollable || content <= available) };
}
