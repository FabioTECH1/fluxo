export type LaravelFeatureId = 'scheduler' | 'nightwatch' | 'queueWorker' | 'horizon' | 'octane' | 'maintenance';

export interface LaravelFeatureControl {
  id: LaravelFeatureId;
  label: string;
  enabled: boolean;
  disabled: boolean;
  description: string;
}
