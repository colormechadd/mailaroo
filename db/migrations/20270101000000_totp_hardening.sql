-- migrate:up
ALTER TABLE public."user"
    ADD COLUMN last_totp_step bigint NOT NULL DEFAULT 0;

ALTER TABLE public.totp_pending
    ADD COLUMN failed_attempts integer NOT NULL DEFAULT 0;

-- migrate:down
ALTER TABLE public.totp_pending DROP COLUMN failed_attempts;
ALTER TABLE public."user" DROP COLUMN last_totp_step;
