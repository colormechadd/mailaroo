-- migrate:up

CREATE TABLE "user" (
    id TEXT NOT NULL PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    is_active BOOLEAN DEFAULT 1,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    is_admin BOOLEAN NOT NULL DEFAULT 0,
    totp_enabled BOOLEAN NOT NULL DEFAULT 0,
    totp_secret TEXT,
    totp_backup_codes TEXT NOT NULL DEFAULT '[]',
    recovery_email TEXT NOT NULL DEFAULT '',
    custom_css TEXT NOT NULL DEFAULT ''
);

CREATE TABLE mailbox (
    id TEXT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE mailbox_user (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    is_active BOOLEAN NOT NULL DEFAULT 1,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE address_mapping (
    id TEXT NOT NULL PRIMARY KEY,
    address_pattern TEXT NOT NULL,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    priority INTEGER DEFAULT 0,
    is_active BOOLEAN DEFAULT 1,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE contact (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    first_name TEXT NOT NULL DEFAULT '',
    last_name TEXT NOT NULL DEFAULT '',
    email TEXT NOT NULL,
    phone TEXT NOT NULL DEFAULT '',
    street TEXT NOT NULL DEFAULT '',
    city TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT '',
    postal_code TEXT NOT NULL DEFAULT '',
    country TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    custom_css TEXT NOT NULL DEFAULT '',
    is_favorite BOOLEAN NOT NULL DEFAULT 0,
    create_datetime DATETIME NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    UNIQUE (mailbox_id, email)
);

CREATE TABLE dkim_key (
    id TEXT NOT NULL PRIMARY KEY,
    domain TEXT NOT NULL,
    selector TEXT NOT NULL DEFAULT 'mailaroo',
    key_data BLOB NOT NULL,
    is_active BOOLEAN DEFAULT 1,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    UNIQUE (domain, selector)
);

CREATE TABLE sending_address (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    address TEXT NOT NULL,
    is_active BOOLEAN DEFAULT 1,
    display_name TEXT,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    UNIQUE (user_id, address)
);

CREATE TABLE draft (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    sending_address_id TEXT REFERENCES sending_address(id) ON DELETE SET NULL,
    to_address TEXT NOT NULL DEFAULT '',
    cc_address TEXT NOT NULL DEFAULT '',
    bcc_address TEXT NOT NULL DEFAULT '',
    subject TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    body_html TEXT NOT NULL DEFAULT '',
    in_reply_to TEXT,
    "references" TEXT,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE ingestion (
    id TEXT NOT NULL PRIMARY KEY,
    message_id TEXT,
    from_address TEXT,
    to_address TEXT,
    status TEXT NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE ingestion_step (
    id TEXT NOT NULL PRIMARY KEY,
    ingestion_id TEXT NOT NULL REFERENCES ingestion(id) ON DELETE CASCADE,
    step_name TEXT NOT NULL,
    status TEXT NOT NULL,
    details TEXT,
    duration_ms INTEGER,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE thread (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    subject TEXT,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE email (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    address_mapping_id TEXT REFERENCES address_mapping(id) ON DELETE SET NULL,
    ingestion_id TEXT REFERENCES ingestion(id) ON DELETE SET NULL,
    thread_id TEXT REFERENCES thread(id) ON DELETE SET NULL,
    sending_address_id TEXT REFERENCES sending_address(id) ON DELETE SET NULL,
    user_id TEXT REFERENCES "user"(id) ON DELETE SET NULL,
    message_id TEXT NOT NULL,
    subject TEXT,
    from_address TEXT NOT NULL,
    to_address TEXT NOT NULL,
    reply_to_address TEXT,
    in_reply_to TEXT,
    "references" TEXT,
    storage_key TEXT NOT NULL,
    size INTEGER NOT NULL,
    stored_size INTEGER NOT NULL DEFAULT 0,
    body_plain TEXT,
    receive_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    read_datetime DATETIME,
    star_datetime DATETIME,
    is_read BOOLEAN DEFAULT 0,
    is_star BOOLEAN DEFAULT 0,
    direction TEXT NOT NULL CHECK (direction IN ('INBOUND', 'OUTBOUND')),
    status TEXT NOT NULL DEFAULT 'INBOX' CHECK (status IN ('QUARANTINED', 'DELETED', 'INBOX', 'ARCHIVED')),
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    purged_datetime DATETIME,
    category TEXT NOT NULL DEFAULT ''
);

CREATE VIRTUAL TABLE email_fts USING fts5(
    subject,
    from_address,
    to_address,
    body_plain,
    content='email',
    content_rowid='rowid',
    tokenize='porter unicode61'
);

CREATE TRIGGER email_fts_ai AFTER INSERT ON email BEGIN
    INSERT INTO email_fts(rowid, subject, from_address, to_address, body_plain)
    VALUES (new.rowid, COALESCE(new.subject, ''), COALESCE(new.from_address, ''), COALESCE(new.to_address, ''), COALESCE(new.body_plain, ''));
END;

CREATE TRIGGER email_fts_ad AFTER DELETE ON email BEGIN
    INSERT INTO email_fts(email_fts, rowid, subject, from_address, to_address, body_plain)
    VALUES ('delete', old.rowid, COALESCE(old.subject, ''), COALESCE(old.from_address, ''), COALESCE(old.to_address, ''), COALESCE(old.body_plain, ''));
END;

CREATE TRIGGER email_fts_au AFTER UPDATE OF subject, from_address, to_address, body_plain ON email BEGIN
    INSERT INTO email_fts(email_fts, rowid, subject, from_address, to_address, body_plain)
    VALUES ('delete', old.rowid, COALESCE(old.subject, ''), COALESCE(old.from_address, ''), COALESCE(old.to_address, ''), COALESCE(old.body_plain, ''));
    INSERT INTO email_fts(rowid, subject, from_address, to_address, body_plain)
    VALUES (new.rowid, COALESCE(new.subject, ''), COALESCE(new.from_address, ''), COALESCE(new.to_address, ''), COALESCE(new.body_plain, ''));
END;

CREATE TABLE email_attachment (
    id TEXT NOT NULL PRIMARY KEY,
    email_id TEXT NOT NULL REFERENCES email(id) ON DELETE CASCADE,
    filename TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size INTEGER NOT NULL,
    storage_key TEXT NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE outbound_job (
    id TEXT NOT NULL PRIMARY KEY,
    email_id TEXT REFERENCES email(id) ON DELETE SET NULL,
    from_address TEXT NOT NULL,
    recipients TEXT NOT NULL,
    raw_message BLOB NOT NULL,
    status TEXT NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'SENDING', 'DELIVERED', 'DEFERRED', 'FAILED')),
    attempt_count INTEGER NOT NULL DEFAULT 0,
    max_attempts INTEGER NOT NULL DEFAULT 5,
    last_error TEXT,
    next_attempt_datetime DATETIME NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    delivery_datetime DATETIME,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE outbound_job_attempt (
    id TEXT NOT NULL PRIMARY KEY,
    job_id TEXT NOT NULL REFERENCES outbound_job(id) ON DELETE CASCADE,
    attempt_number INTEGER NOT NULL,
    outcome TEXT NOT NULL,
    server_response TEXT,
    attempt_datetime DATETIME NOT NULL DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE greylist_entry (
    id TEXT NOT NULL PRIMARY KEY,
    ip_address TEXT NOT NULL,
    from_address TEXT NOT NULL,
    to_address TEXT NOT NULL,
    first_seen DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    last_seen DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    pass_count INTEGER NOT NULL DEFAULT 0,
    UNIQUE (ip_address, from_address, to_address)
);

CREATE TABLE ip_block (
    id TEXT NOT NULL PRIMARY KEY,
    ip_address TEXT NOT NULL,
    reason TEXT,
    blocked_until DATETIME,
    is_permanent BOOLEAN NOT NULL DEFAULT 0,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE mailbox_block_rule (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    user_id TEXT REFERENCES "user"(id) ON DELETE SET NULL,
    address_pattern TEXT NOT NULL,
    is_active BOOLEAN DEFAULT 1,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE mailbox_filter_rule (
    id TEXT NOT NULL PRIMARY KEY,
    mailbox_id TEXT NOT NULL REFERENCES mailbox(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    priority INTEGER NOT NULL DEFAULT 0,
    is_active BOOLEAN DEFAULT 1,
    match_all BOOLEAN DEFAULT 1,
    action TEXT NOT NULL,
    stop_processing BOOLEAN DEFAULT 1,
    created_by_user_id TEXT REFERENCES "user"(id) ON DELETE SET NULL,
    updated_by_user_id TEXT REFERENCES "user"(id) ON DELETE SET NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now')),
    update_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE mailbox_filter_condition (
    id TEXT NOT NULL PRIMARY KEY,
    rule_id TEXT NOT NULL REFERENCES mailbox_filter_rule(id) ON DELETE CASCADE,
    field TEXT NOT NULL,
    operator TEXT NOT NULL,
    value TEXT,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE webmail_session (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    remote_ip TEXT,
    user_agent TEXT,
    expires_datetime DATETIME NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE totp_pending (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    expires_datetime DATETIME NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

CREATE TABLE password_reset (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES "user"(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    expires_datetime DATETIME NOT NULL,
    create_datetime DATETIME DEFAULT (strftime('%Y-%m-%d %H:%M:%f+00:00', 'now'))
);

-- Indexes
CREATE INDEX idx_address_mapping_pattern ON address_mapping (address_pattern);
CREATE INDEX idx_contact_mailbox_id ON contact (mailbox_id);
CREATE INDEX idx_contact_mailbox_email ON contact (mailbox_id, email);
CREATE INDEX idx_contact_mailbox_name ON contact (mailbox_id, last_name, first_name);
CREATE INDEX idx_email_mailbox_id ON email (mailbox_id);
CREATE INDEX idx_email_address_mapping_id ON email (address_mapping_id);
CREATE INDEX idx_email_ingestion_id ON email (ingestion_id);
CREATE INDEX idx_email_thread_id ON email (thread_id);
CREATE INDEX idx_email_sending_address_id ON email (sending_address_id);
CREATE INDEX idx_email_user_id ON email (user_id);
CREATE INDEX idx_email_message_id ON email (message_id);
CREATE INDEX idx_email_receive_datetime ON email (receive_datetime DESC);
CREATE INDEX idx_email_direction ON email (direction);
CREATE INDEX idx_email_status ON email (status);
CREATE INDEX idx_email_is_read ON email (is_read);
CREATE INDEX idx_email_is_star ON email (is_star);
CREATE INDEX idx_greylist_lookup ON greylist_entry (ip_address, from_address, to_address);
CREATE INDEX idx_ingestion_step_ingestion_id ON ingestion_step (ingestion_id);
CREATE INDEX idx_ip_block_ip ON ip_block (ip_address);
CREATE INDEX idx_ip_block_until ON ip_block (blocked_until) WHERE is_permanent = 0;
CREATE INDEX idx_mailbox_block_rule_mailbox_id ON mailbox_block_rule (mailbox_id);
CREATE UNIQUE INDEX idx_mailbox_user_active ON mailbox_user (mailbox_id, user_id) WHERE is_active = 1;
CREATE INDEX idx_mailbox_user_mailbox_id ON mailbox_user (mailbox_id);
CREATE INDEX idx_mailbox_user_user_id ON mailbox_user (user_id);
CREATE INDEX idx_filter_rule_mailbox_id ON mailbox_filter_rule (mailbox_id);
CREATE INDEX idx_filter_rule_priority ON mailbox_filter_rule (mailbox_id, priority);
CREATE INDEX idx_filter_condition_rule_id ON mailbox_filter_condition (rule_id);
CREATE INDEX idx_outbound_job_status_next ON outbound_job (status, next_attempt_datetime) WHERE status IN ('QUEUED', 'DEFERRED');
CREATE INDEX idx_outbound_job_attempt_job_id ON outbound_job_attempt (job_id);
CREATE INDEX idx_password_reset_token ON password_reset (token);
CREATE INDEX idx_sending_address_user_id ON sending_address (user_id);
CREATE INDEX idx_thread_mailbox_id ON thread (mailbox_id);
CREATE INDEX idx_webmail_session_token ON webmail_session (token);

-- migrate:down

DROP TRIGGER IF EXISTS email_fts_au;
DROP TRIGGER IF EXISTS email_fts_ad;
DROP TRIGGER IF EXISTS email_fts_ai;
DROP TABLE IF EXISTS email_fts;

DROP TABLE IF EXISTS password_reset;
DROP TABLE IF EXISTS totp_pending;
DROP TABLE IF EXISTS webmail_session;
DROP TABLE IF EXISTS mailbox_filter_condition;
DROP TABLE IF EXISTS mailbox_filter_rule;
DROP TABLE IF EXISTS mailbox_block_rule;
DROP TABLE IF EXISTS ip_block;
DROP TABLE IF EXISTS greylist_entry;
DROP TABLE IF EXISTS outbound_job_attempt;
DROP TABLE IF EXISTS outbound_job;
DROP TABLE IF EXISTS email_attachment;
DROP TABLE IF EXISTS email;
DROP TABLE IF EXISTS thread;
DROP TABLE IF EXISTS ingestion_step;
DROP TABLE IF EXISTS ingestion;
DROP TABLE IF EXISTS draft;
DROP TABLE IF EXISTS sending_address;
DROP TABLE IF EXISTS dkim_key;
DROP TABLE IF EXISTS contact;
DROP TABLE IF EXISTS address_mapping;
DROP TABLE IF EXISTS mailbox_user;
DROP TABLE IF EXISTS mailbox;
DROP TABLE IF EXISTS "user";
