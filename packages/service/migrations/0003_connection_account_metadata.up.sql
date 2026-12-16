alter table connections
  add column if not exists account_metadata jsonb;
