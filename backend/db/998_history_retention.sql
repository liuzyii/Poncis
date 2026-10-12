SET search_path = app, public;

-- Writers serialize edits of the owning source/translation/term before appending its
-- current snapshot. Retention is atomic with that write, including offline imports.
CREATE FUNCTION app.limit_source_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM app.source_history WHERE source_id = NEW.source_id AND id IN (
        SELECT id FROM app.source_history WHERE source_id = NEW.source_id
        ORDER BY id DESC OFFSET 5
    );
    RETURN NEW;
END $$;

CREATE FUNCTION app.limit_translation_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM app.translation_history WHERE translation_id = NEW.translation_id AND id IN (
        SELECT id FROM app.translation_history WHERE translation_id = NEW.translation_id
        ORDER BY id DESC OFFSET 5
    );
    RETURN NEW;
END $$;

CREATE FUNCTION app.limit_term_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM app.term_history WHERE term_id = NEW.term_id AND id IN (
        SELECT id FROM app.term_history WHERE term_id = NEW.term_id
        ORDER BY id DESC OFFSET 5
    );
    RETURN NEW;
END $$;

CREATE TRIGGER source_history_limit AFTER INSERT ON app.source_history
    FOR EACH ROW EXECUTE FUNCTION app.limit_source_history();
CREATE TRIGGER translation_history_limit AFTER INSERT ON app.translation_history
    FOR EACH ROW EXECUTE FUNCTION app.limit_translation_history();
CREATE TRIGGER term_history_limit AFTER INSERT ON app.term_history
    FOR EACH ROW EXECUTE FUNCTION app.limit_term_history();
