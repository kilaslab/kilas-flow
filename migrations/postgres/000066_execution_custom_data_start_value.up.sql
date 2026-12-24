-- The value a key of a run's custom data had in the request that started the
-- run (an event or a tool call); null for a key an Execution Data node saved.
--
-- A retry starts with these: who a run is about stays true, what its workflow
-- found out on the way may not. The value is kept beside data_value because the
-- workflow can save another one under the same key. Every row there is so far
-- came from a node.
ALTER TABLE "execution_custom_data" ADD COLUMN "start_value" varchar(255);
