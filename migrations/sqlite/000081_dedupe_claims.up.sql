-- Who let a value through a Remove Duplicates node. A server that stopped in the middle
-- of a run left its values in the history, and the run that started again dropped the
-- items it had itself let through, as if another had dealt with them.
--
-- claimed_by names the run and the attempt at it (repository.DedupeClaimant), empty in
-- the rows of before: those count for every run, as they did. moves has the same for the
-- last steps of a mark, as JSON.

ALTER TABLE `dedupe_keys` ADD COLUMN `claimed_by` text NOT NULL DEFAULT '';
ALTER TABLE `dedupe_marks` ADD COLUMN `moves` text NOT NULL DEFAULT '';
