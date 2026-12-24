-- Reverse of 000066: the custom data stays, where it came from is forgotten.
ALTER TABLE "execution_custom_data" DROP COLUMN IF EXISTS "start_value";
