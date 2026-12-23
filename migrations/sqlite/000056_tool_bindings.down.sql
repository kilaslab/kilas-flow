-- Reverse of 000056_tool_bindings.up.sql. An active workflow stops publishing
-- its tools; its executions are history and stay.

DROP TABLE IF EXISTS `tool_bindings`;
