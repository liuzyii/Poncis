SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.membership_requests (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    kind text NOT NULL,
    team_id bigint NOT NULL,
    user_id bigint NOT NULL,
    created_by bigint NOT NULL,
    creator_name_snapshot text DEFAULT '' NOT NULL,
    role_id bigint,
    status text DEFAULT 'pending'::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    decided_by bigint,
    decided_at timestamp with time zone,
    CONSTRAINT membership_requests_check1 CHECK ((expires_at > created_at)),
    CONSTRAINT membership_requests_check2 CHECK (((status = 'pending'::text) = (decided_at IS NULL))),
    CONSTRAINT membership_requests_check3 CHECK (((status = 'pending'::text) = (decided_by IS NULL))),
    CONSTRAINT membership_requests_check4 CHECK (((kind <> 'application'::text) OR (user_id = created_by))),
    CONSTRAINT membership_requests_check5 CHECK (((kind <> 'invitation'::text) OR (user_id <> created_by))),
    CONSTRAINT membership_requests_check6 CHECK (((decided_at IS NULL) OR (decided_at >= created_at))),
    CONSTRAINT membership_requests_check7 CHECK (((status <> 'accepted'::text) OR (decided_at <= expires_at))),
    CONSTRAINT membership_requests_check8 CHECK (((kind <> 'invitation'::text) OR (status <> 'pending'::text) OR (role_id IS NOT NULL))),
    CONSTRAINT membership_requests_kind_check CHECK ((kind = ANY (ARRAY['invitation'::text, 'application'::text]))),
    CONSTRAINT membership_requests_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'accepted'::text, 'rejected'::text, 'withdrawn'::text]))),
    CONSTRAINT membership_requests_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_pkey PRIMARY KEY (id);

CREATE INDEX membership_requests_creator ON app.membership_requests USING btree (created_by, id);

CREATE UNIQUE INDEX membership_requests_pending ON app.membership_requests USING btree (team_id, user_id) WHERE (status = 'pending'::text);

CREATE INDEX membership_requests_scope ON app.membership_requests USING btree (team_id, id);

CREATE INDEX membership_requests_user ON app.membership_requests USING btree (user_id, id);

;
