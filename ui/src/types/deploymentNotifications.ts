export type NotificationChannel = 'telegram' | 'slack' | 'discord' | 'email';

export interface TelegramConnection {
  id?: string;
  url?: string;
  chat_id?: string;
  simulated?: boolean;
}

export interface NotificationAddress {
  chat_id?: string;
  smtp_host?: string;
  smtp_port?: number;
  smtp_tls?: 'tls' | 'starttls';
  username?: string;
  from?: string;
  recipients?: string[];
}

export interface NotificationDestination extends NotificationAddress {
  channel: NotificationChannel;
  enabled: boolean;
  secret_set: boolean;
  revision: number;
  last_error?: string;
}

export interface NotificationSettings {
  channels: NotificationDestination[];
}

export interface NotificationChannelUpdate extends NotificationAddress {
  enabled: boolean;
  revision: number;
  secret?: string;
}
