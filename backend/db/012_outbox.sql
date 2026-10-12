SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.outbox (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    object_id bigint NOT NULL CHECK (object_id > 0),
    kind text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    dispatched_at timestamp with time zone
);



ALTER TABLE ONLY app.outbox
    ADD CONSTRAINT outbox_pkey PRIMARY KEY (id);

CREATE INDEX outbox_pending ON app.outbox USING btree (id) WHERE (dispatched_at IS NULL);

CREATE TRIGGER project_user_edit AFTER INSERT ON app.outbox FOR EACH ROW EXECUTE FUNCTION app.record_project_user_edit();

;
