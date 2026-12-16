-- Reverse of 000053_dedupe_history.up.sql. Every workflow's deduplication
-- history goes with it; the next run lets everything through once more.

DROP TABLE IF EXISTS `dedupe_marks`;
DROP TABLE IF EXISTS `dedupe_keys`;
