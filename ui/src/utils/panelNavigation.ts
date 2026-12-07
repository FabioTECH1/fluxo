function icon(path: string) {
  return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${path}"/></svg>`;
}

export const panelNavigation = [
  { to: '/overview', label: 'Overview', also: ['/'], icon: icon('M3 12h4l3 6 4-12 3 6h4') },
  { to: '/sites', label: 'Sites', icon: icon('M3 5h18v14H3zM3 9h18M7 7h.01M10 7h.01') },
  { to: '/storage', label: 'Storage', icon: icon('M4 6a8 3 0 1 0 16 0a8 3 0 1 0-16 0M4 6v12a8 3 0 0 0 16 0V6M4 12a8 3 0 0 0 16 0') },
  { to: '/processes', label: 'Processes', icon: icon('M4 6h16M4 12h16M4 18h16') },
  { to: '/runtime', label: 'Runtime', icon: icon('M3 4h18v16H3zM7 9l3 3-3 3M12 15h5') },
  { to: '/observe', label: 'Observe', icon: icon('M3 18h18M6 15v-4M12 15V6M18 15V9') },
  { to: '/settings', label: 'Settings', icon: icon('M4 7h16M4 17h16M8 4v6M16 14v6') },
];

export function navigationItemActive(path: string, item: { to: string; match?: string; also?: string[] }) {
  const base = item.match || item.to;
  return path === base || path.startsWith(base + '/') || !!item.also?.includes(path);
}
