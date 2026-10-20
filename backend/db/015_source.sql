SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.source (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    page_id bigint NOT NULL,
    "order" bigint NOT NULL CHECK ("order" > 0),
    raw text DEFAULT ''::text NOT NULL CHECK (length(raw)<=1000),
    x numeric(5,4),
    y numeric(5,4),
    position_type text,
    CONSTRAINT source_check CHECK (((x IS NULL) = (y IS NULL))),
    CONSTRAINT source_position_type_check CHECK ((position_type = ANY (ARRAY['inside'::text, 'outside'::text]))),
    CONSTRAINT source_x_check CHECK (x IS NULL OR x BETWEEN 0 AND 1),
    CONSTRAINT source_y_check CHECK (y IS NULL OR y BETWEEN 0 AND 1)
);

ALTER TABLE ONLY app.source
    ADD CONSTRAINT source_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app.source
    ADD CONSTRAINT source_page_order_key UNIQUE (page_id, "order") DEFERRABLE INITIALLY DEFERRED;

;
