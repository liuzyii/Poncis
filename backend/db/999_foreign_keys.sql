SET search_path = app, public;

ALTER TABLE ONLY app.assets
    ADD CONSTRAINT assets_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.assets
    ADD CONSTRAINT assets_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.assets
    ADD CONSTRAINT assets_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.comments
    ADD CONSTRAINT comments_source_id_project_id_fkey FOREIGN KEY (source_id, project_id) REFERENCES app.sources(id, project_id);

ALTER TABLE ONLY app.comments
    ADD CONSTRAINT comments_target_id_project_id_fkey FOREIGN KEY (target_id, project_id) REFERENCES app.targets(id, project_id);

ALTER TABLE ONLY app.comments
    ADD CONSTRAINT comments_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_artifact_asset_id_project_id_fkey FOREIGN KEY (artifact_asset_id, project_id) REFERENCES app.assets(id, project_id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_created_by_fkey FOREIGN KEY (created_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_scope_file_id_project_id_fkey FOREIGN KEY (scope_file_id, project_id) REFERENCES app.files(id, project_id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_target_id_project_id_fkey FOREIGN KEY (target_id, project_id) REFERENCES app.targets(id, project_id);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_asset_id_project_id_fkey FOREIGN KEY (asset_id, project_id) REFERENCES app.assets(id, project_id);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_file_id_project_id_fkey FOREIGN KEY (file_id, project_id) REFERENCES app.files(id, project_id);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_previous_version_id_file_id_fkey FOREIGN KEY (previous_version_id, file_id) REFERENCES app.file_versions(id, file_id);

ALTER TABLE ONLY app.files
    ADD CONSTRAINT files_active_version_id_id_fkey FOREIGN KEY (active_version_id, id) REFERENCES app.file_versions(id, file_id) DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE ONLY app.files
    ADD CONSTRAINT files_parent_id_project_id_fkey FOREIGN KEY (parent_id, project_id) REFERENCES app.files(id, project_id);

ALTER TABLE ONLY app.files
    ADD CONSTRAINT files_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.join_settings
    ADD CONSTRAINT join_settings_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_created_by_fkey FOREIGN KEY (created_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_decided_by_fkey FOREIGN KEY (decided_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_role_id_team_id_fkey FOREIGN KEY (role_id, team_id) REFERENCES app.roles(id, team_id) ON DELETE SET NULL (role_id);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.membership_requests
    ADD CONSTRAINT membership_requests_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_role_id_fkey FOREIGN KEY (role_id) REFERENCES app.roles(id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_role_id_project_id_fkey FOREIGN KEY (role_id, project_id) REFERENCES app.roles(id, project_id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_role_id_team_id_fkey FOREIGN KEY (role_id, team_id) REFERENCES app.roles(id, team_id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.operation_requests
    ADD CONSTRAINT operation_requests_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.operation_requests
    ADD CONSTRAINT operation_requests_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.outbox
    ADD CONSTRAINT outbox_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_file_version_id_project_id_fkey FOREIGN KEY (file_version_id, project_id) REFERENCES app.file_versions(id, project_id);

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_initiated_by_fkey FOREIGN KEY (initiated_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_target_id_project_id_fkey FOREIGN KEY (target_id, project_id) REFERENCES app.targets(id, project_id);

ALTER TABLE ONLY app.project_sets
    ADD CONSTRAINT project_sets_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.project_tags
    ADD CONSTRAINT project_tags_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.project_user_edits
    ADD CONSTRAINT project_user_edits_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.project_user_edits
    ADD CONSTRAINT project_user_edits_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.projects
    ADD CONSTRAINT projects_project_set_id_fkey FOREIGN KEY (project_set_id) REFERENCES app.project_sets(id);

ALTER TABLE ONLY app.role_permissions
    ADD CONSTRAINT role_permissions_role_id_fkey FOREIGN KEY (role_id) REFERENCES app.roles(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.roles
    ADD CONSTRAINT roles_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.roles
    ADD CONSTRAINT roles_team_id_fkey FOREIGN KEY (team_id) REFERENCES app.teams(id);

ALTER TABLE ONLY app.sessions
    ADD CONSTRAINT sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.source_history
    ADD CONSTRAINT source_history_source_id_fkey FOREIGN KEY (source_id) REFERENCES app.sources(id);

ALTER TABLE ONLY app.sources
    ADD CONSTRAINT sources_file_version_id_project_id_fkey FOREIGN KEY (file_version_id, project_id) REFERENCES app.file_versions(id, project_id);

ALTER TABLE ONLY app.targets
    ADD CONSTRAINT targets_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.teams
    ADD CONSTRAINT teams_avatar_asset_id_fkey FOREIGN KEY (avatar_asset_id) REFERENCES app.assets(id);

ALTER TABLE ONLY app.term_bases
    ADD CONSTRAINT term_bases_project_set_id_fkey FOREIGN KEY (project_set_id) REFERENCES app.project_sets(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.terms
    ADD CONSTRAINT terms_term_base_id_fkey FOREIGN KEY (term_base_id) REFERENCES app.term_bases(id) ON DELETE CASCADE;

ALTER TABLE ONLY app.analysis_tasks
    ADD CONSTRAINT analysis_tasks_file_id_project_id_fkey FOREIGN KEY (file_id, project_id) REFERENCES app.files(id, project_id);

ALTER TABLE ONLY app.analysis_tasks
    ADD CONSTRAINT analysis_tasks_file_version_id_project_id_fkey FOREIGN KEY (file_version_id, project_id) REFERENCES app.file_versions(id, project_id);

ALTER TABLE ONLY app.analysis_tasks
    ADD CONSTRAINT analysis_tasks_initiated_by_fkey FOREIGN KEY (initiated_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.analysis_tasks
    ADD CONSTRAINT analysis_tasks_project_id_fkey FOREIGN KEY (project_id) REFERENCES app.projects(id);

ALTER TABLE ONLY app.translation_history
    ADD CONSTRAINT translation_history_task_id_fkey FOREIGN KEY (task_id) REFERENCES app.prefill_tasks(id);

ALTER TABLE ONLY app.translation_history
    ADD CONSTRAINT translation_history_translation_id_fkey FOREIGN KEY (translation_id) REFERENCES app.translations(id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_contributor_id_fkey FOREIGN KEY (contributor_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_selector_id_fkey FOREIGN KEY (selector_id) REFERENCES app.users(id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_source_id_project_id_fkey FOREIGN KEY (source_id, project_id) REFERENCES app.sources(id, project_id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_target_id_project_id_fkey FOREIGN KEY (target_id, project_id) REFERENCES app.targets(id, project_id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_updated_by_fkey FOREIGN KEY (updated_by) REFERENCES app.users(id);

ALTER TABLE ONLY app.users
    ADD CONSTRAINT users_avatar_asset_id_fkey FOREIGN KEY (avatar_asset_id) REFERENCES app.assets(id);

ALTER TABLE app.analysis_tasks ADD CONSTRAINT analysis_tasks_file_version_owner_fk FOREIGN KEY (file_version_id, file_id) REFERENCES app.file_versions(id, file_id);
