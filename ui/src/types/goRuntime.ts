export interface GoRuntimeStatus {
  enabled: boolean;
  toolchain_ready: boolean;
  compiler_ready?: boolean;
  frontend_ready?: boolean;
  go_version: string;
  node_version: string;
  npm_version: string;
  go_source: 'managed' | 'configured' | 'path';
  create_enabled?: boolean;
  compilers?: { version: string; source: string; default: boolean; ready: boolean }[];
}

export interface GoRelease {
  version: string;
  os: string;
  arch: string;
  filename: string;
  sha256: string;
  size: number;
  kind: 'archive';
}

export interface GoCompilerSite {
  id: number;
  domain: string;
  version?: string;
  previous?: string;
  source: string;
  pinned: boolean;
}

export interface GoCompilerOperation {
  id: string;
  status: 'running' | 'succeeded' | 'failed' | 'interrupted';
  error?: string;
}

export interface GoCompilerStatus {
  snapshot: {
    checked_at: number;
    attempted_at: number;
    releases: GoRelease[];
    error?: string;
  };
  installed: { release: GoRelease; compiler_sha256: string; needs_attention?: boolean }[];
  sites: GoCompilerSite[];
  default_version: string;
  default_source: string;
  operation?: GoCompilerOperation;
}

export interface GoCompilerReview {
  action: 'install' | 'select' | 'restore' | 'default' | 'remove';
  version?: string;
  site_id?: number;
}

export interface GoCompilerPlan {
  id: string;
  request: GoCompilerReview;
  release?: GoRelease;
  current_version: string;
  candidate_version: string;
  next_default_version?: string;
  sites: GoCompilerSite[];
  requirements: { minimum?: string; suggested?: string; workspace: boolean };
  expires_at: number;
}
