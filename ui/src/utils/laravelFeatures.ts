export type LaravelFeatureId = 'scheduler' | 'nightwatch' | 'queueWorker' | 'horizon' | 'octane' | 'maintenance';

export interface LaravelFeatureControl {
  id: LaravelFeatureId;
  label: string;
  enabled: boolean;
  disabled: boolean;
  description: string;
  pending?: boolean;
  configurable?:boolean;
  checkPending?: boolean;
}

export interface CompiledLaravelFeatures {
  scheduler_available?: boolean;
  scheduler_enabled?: boolean;
  scheduler_pending?: boolean;
  scheduler_configured?: boolean;
  scheduler_state?: string;
  queue_worker_available?: boolean;
  queue_worker_supported?: boolean;
  queue_worker_enabled?: boolean;
  queue_worker_setup?: string;
  queue_connection?: string;
  queue_worker_config?:Record<string,any>;
  maintenance_available?: boolean;
  in_maintenance?: boolean;
}
