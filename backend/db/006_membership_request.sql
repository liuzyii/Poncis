SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.membership_request (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    kind text NOT NULL,
    team_id bigint NOT NULL,
    user_id bigint NOT NULL,
    created_by bigint NOT NULL,
    role_id bigint,
    status text DEFAULT 'pending'::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at bigint DEFAULT app.now_ms() NOT NULL,
    expires_at bigint NOT NULL,
    decided_at bigint,
    CONSTRAINT membership_request_decision_state CHECK ((status = 'pending') = (decided_at IS NULL)),
    CONSTRAINT membership_request_kind_check CHECK ((kind = ANY (ARRAY['invitation'::text, 'application'::text]))),
    CONSTRAINT membership_request_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'accepted'::text, 'rejected'::text, 'withdrawn'::text]))),
    CONSTRAINT membership_request_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.membership_request
    ADD CONSTRAINT membership_request_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX membership_request_pending ON app.membership_request USING btree (team_id, user_id) WHERE (status = 'pending'::text);

CREATE INDEX membership_request_scope ON app.membership_request USING btree (team_id, id);

CREATE INDEX membership_request_user ON app.membership_request USING btree (user_id, id);

;
