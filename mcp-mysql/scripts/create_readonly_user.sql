-- Create the read-only MySQL account the MCP server connects with.
--
-- Run as a privileged account, replacing the password with a strong random one:
--   mysql -h127.0.0.1 -uroot < scripts/create_readonly_user.sql
--
-- The account can read the northwind schema and nothing else: no INSERT,
-- UPDATE, DELETE, DROP, no access to other schemas, no FILE or PROCESS.

CREATE USER IF NOT EXISTS 'northwind_ro'@'%' IDENTIFIED BY 'CHANGE_ME';
GRANT SELECT, SHOW VIEW ON northwind.* TO 'northwind_ro'@'%';
FLUSH PRIVILEGES;

-- Verify:
--   mysql -h127.0.0.1 -unorthwind_ro -p northwind -e "SELECT COUNT(*) FROM customers;"
--   mysql -h127.0.0.1 -unorthwind_ro -p northwind -e "DELETE FROM customers;"
--   -> ERROR 1142 (42000): DELETE command denied to user 'northwind_ro'@'localhost'
