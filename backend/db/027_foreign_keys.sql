SET search_path = app, public;

ALTER TABLE app.translation ADD CONSTRAINT translation_creator_fk FOREIGN KEY(created_by) REFERENCES app.usr(id);
ALTER TABLE app.term ADD CONSTRAINT term_creator_fk FOREIGN KEY(created_by) REFERENCES app.usr(id);

ALTER TABLE ONLY app.asset
    ADD CONSTRAINT asset_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.project(id);

ALTER TABLE ONLY app.comment
    ADD CONSTRAINT comment_source_fkey FOREIGN KEY (source_id) REFERENCES app.source(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.comment
    ADD CONSTRAINT comment_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.usr(id);

ALTER TABLE ONLY app.page
    ADD CONSTRAINT page_asset_id_project_id_fkey FOREIGN KEY (asset_id, project_id) REFERENCES app.asset(id, project_id);

ALTER TABLE ONLY app.page
    ADD CONSTRAINT page_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.project(id);

ALTER TABLE ONLY app.membership_request
    ADD CONSTRAINT membership_request_created_by_fkey FOREIGN KEY (created_by) REFERENCES app.usr(id);

ALTER TABLE ONLY app.membership_request
    ADD CONSTRAINT membership_request_role_id_team_id_fkey FOREIGN KEY (role_id, team_id) REFERENCES app.role(id, team_id) ON DELETE SET NULL (role_id);

ALTER TABLE ONLY app.membership_request
    ADD CONSTRAINT membership_request_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.team(id);

ALTER TABLE ONLY app.membership_request
    ADD CONSTRAINT membership_request_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.usr(id);

ALTER TABLE ONLY app.membership
    ADD CONSTRAINT membership_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.project(id);

ALTER TABLE ONLY app.membership
    ADD CONSTRAINT membership_role_id_project_id_fkey FOREIGN KEY (role_id, project_id) REFERENCES app.role(id, project_id);

ALTER TABLE ONLY app.membership
    ADD CONSTRAINT membership_role_id_team_id_fkey FOREIGN KEY (role_id, team_id) REFERENCES app.role(id, team_id);

ALTER TABLE ONLY app.membership
    ADD CONSTRAINT membership_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.team(id);

ALTER TABLE ONLY app.membership
    ADD CONSTRAINT membership_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.usr(id);

ALTER TABLE ONLY app.project_set
    ADD CONSTRAINT project_set_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.team(id);

ALTER TABLE ONLY app.project_user_edit
    ADD CONSTRAINT project_user_edit_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.project(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.project_user_edit
    ADD CONSTRAINT project_user_edit_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.usr(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.project
    ADD CONSTRAINT project_project_set_id_fkey FOREIGN KEY (project_set_id) REFERENCES app.project_set(id);

ALTER TABLE ONLY app.role_permission
    ADD CONSTRAINT role_permission_role_id_fkey FOREIGN KEY (role_id) REFERENCES app.role(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.role
    ADD CONSTRAINT role_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.project(id);

ALTER TABLE ONLY app.role
    ADD CONSTRAINT role_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.team(id);

ALTER TABLE ONLY app.source
    ADD CONSTRAINT source_page_fkey FOREIGN KEY (page_id) REFERENCES app.page(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.term_base
    ADD CONSTRAINT term_base_project_set_id_fkey FOREIGN KEY (project_set_id) REFERENCES app.project_set(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.term
    ADD CONSTRAINT term_term_base_id_fkey FOREIGN KEY (term_base_id) REFERENCES app.term_base(id) ON DELETE CASCADE;


ALTER TABLE app.work_run ADD CONSTRAINT work_run_set_fk FOREIGN KEY(project_set_id) REFERENCES app.project_set(id) ON DELETE CASCADE;
ALTER TABLE app.work_run ADD CONSTRAINT work_run_project_fk FOREIGN KEY(project_id) REFERENCES app.project(id) ON DELETE CASCADE;
ALTER TABLE app.work_run ADD CONSTRAINT work_run_actor_fk FOREIGN KEY(initiated_by) REFERENCES app.usr(id);
ALTER TABLE app.task ADD CONSTRAINT task_run_fk FOREIGN KEY(run_id) REFERENCES app.work_run(id) ON DELETE CASCADE;
ALTER TABLE app.task_item ADD CONSTRAINT task_item_run_fk FOREIGN KEY(run_id) REFERENCES app.work_run(id) ON DELETE CASCADE;
ALTER TABLE app.export_run ADD CONSTRAINT export_run_artifact_fk FOREIGN KEY(artifact_asset_id) REFERENCES app.asset(id);
