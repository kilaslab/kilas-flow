-- Reverse of chat_memory_messages.up.sql. The stored conversations are lost
-- with the table; nothing else references it.

DROP TABLE IF EXISTS `chat_memory_messages`;
