-- Reverse of 000078_waits_expiry_index.up.sql.

CREATE INDEX "idx_execution_waits_expiry" ON "execution_waits" ("expires_at");
