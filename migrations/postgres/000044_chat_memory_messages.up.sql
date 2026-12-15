-- Durable agent memory (FEAT-mj2nek): the turns a Simple Memory node keeps,
-- in the product's own database instead of one process's heap, so a
-- conversation survives a restart and every worker process reads the same
-- history.
--
-- One row per message rather than one JSON document per session: an append is
-- an INSERT that two processes can make at once without a read-modify-write
-- race, and the window is a LIMIT over the newest ids.
--
-- tenant_id and workflow_id are part of every lookup, exactly as they are part
-- of the in-process key, so a guessed session id never reaches another
-- tenant's or another workflow's conversation. tenant_id is a plain column so
-- the tenant purge finds the table by that name.
--
-- expires_at is stamped from the memory node's own maximum age when the turn
-- is written. The background sweep deletes by it, so a dormant session is
-- removed on the node's schedule without the sweep having to know any node's
-- settings. A read applies the reading node's maximum age to created_at.
--
-- message is the turn as JSON ({"role":…,"content":…}). Pictures and model
-- reasoning are never stored (see appendSessionMemory in internal/ai).
--
-- Table and index names are quoted so database.table_prefix rewrites them.
-- Indent with spaces, never tabs.

CREATE TABLE "chat_memory_messages" (
    "id" bigserial,
    "tenant_id" varchar(64) NOT NULL,
    "workflow_id" varchar(64) NOT NULL,
    "session_id" varchar(255) NOT NULL,
    "message" text NOT NULL,
    "created_at" timestamptz NOT NULL,
    "expires_at" timestamptz NOT NULL,
    PRIMARY KEY ("id")
);

CREATE INDEX "idx_chat_memory_messages_session" ON "chat_memory_messages" ("tenant_id", "workflow_id", "session_id", "id");

CREATE INDEX "idx_chat_memory_messages_expires" ON "chat_memory_messages" ("expires_at");
