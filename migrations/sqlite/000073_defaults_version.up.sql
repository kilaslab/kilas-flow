-- Which of the server's defaults a revision was written against. Every row there
-- is now has 0, up to version 0.1.0. What 1 and later change is in
-- internal/repository/models.go.
--
-- A step that found nothing put out one empty item and now puts out none. A
-- revision with 0 goes on as it was saved.

ALTER TABLE `workflow_versions` ADD COLUMN `defaults_version` integer NOT NULL DEFAULT 0;
