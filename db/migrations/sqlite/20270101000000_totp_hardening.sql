-- migrate:up
ALTER TABLE "user" ADD COLUMN last_totp_step INTEGER NOT NULL DEFAULT 0;
ALTER TABLE totp_pending ADD COLUMN failed_attempts INTEGER NOT NULL DEFAULT 0;

-- migrate:down
ALTER TABLE totp_pending DROP COLUMN failed_attempts;
ALTER TABLE "user" DROP COLUMN last_totp_step;
