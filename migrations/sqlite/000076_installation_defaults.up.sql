-- Which of the server's defaults this installation was made with. A server that
-- is in use already has 0 and keeps its runs and its visitors as it did. A new
-- one has 1: see Installation.DefaultsVersion in internal/repository.
--
-- New is a database that no server has run on yet, told as in 000059.

ALTER TABLE `installations` ADD COLUMN `defaults_version` integer NOT NULL DEFAULT 0;

UPDATE `installations` SET `defaults_version` = 1
  WHERE `sign_in` = 'setup' AND `used` = false
    AND NOT EXISTS (SELECT 1 FROM `tenants` WHERE `id` = 'operator')
    AND NOT EXISTS (SELECT 1 FROM `users`)
    AND NOT EXISTS (SELECT 1 FROM `api_keys`)
    AND NOT EXISTS (SELECT 1 FROM `workflows`)
    AND NOT EXISTS (SELECT 1 FROM `credentials`);
