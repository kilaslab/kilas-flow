-- Reverse of 000068_oauth_apps.up.sql. Every app signed in to /mcp is signed
-- out: an older build knows no such sign-in. API keys are untouched.
--
-- The indexes go with their tables, so only the tables are named.

DROP TABLE "oauth_tokens";
DROP TABLE "oauth_grants";
DROP TABLE "oauth_requests";
DROP TABLE "oauth_clients";
