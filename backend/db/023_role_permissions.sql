SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.role_permissions (
    role_id bigint NOT NULL,
    permission text NOT NULL,
    CONSTRAINT role_permissions_permission_check CHECK ((btrim(permission) <> ''::text))
);

ALTER TABLE ONLY app.role_permissions
    ADD CONSTRAINT role_permissions_pkey PRIMARY KEY (role_id, permission);

;
