export interface Env {
  DB: D1Database;
  TRACKING_KEY: string;
  TRACKING_CURRENT_KEY_VERSION?: string;
  ADMIN_KEY: string;
  [key: `TRACKING_KEY_V${number}`]: string | undefined;
}

export interface PixelPayload {
  r: string; // recipient
  s: string; // subject hash (first 6 chars)
  t: number; // sent timestamp (unix)
}

export interface OpenEvent {
  opened_at: string;
  country: string | null;
  region: string | null;
  city: string | null;
  timezone: string | null;
  is_bot: number;
  bot_type: string | null;
}

export interface OpenRecord extends OpenEvent {
  tracking_id: string;
  recipient: string;
  subject_hash: string;
  sent_at: string;
}
