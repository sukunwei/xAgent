"""The Northwind MCP server: three read-only tools over the MySQL sample data."""

from __future__ import annotations

import asyncio
import logging
from typing import Any

from mcp.server import MCPServer

from .config import Config
from .db import Database, DatabaseError
from .guard import UnsafeSQLError

__all__ = ["build_server"]

logger = logging.getLogger(__name__)

INSTRUCTIONS = """\
Read-only access to the Northwind sample database (MySQL).

Start with `list_tables` to see what is available and `describe_table` to learn
a table's columns, then use `run_query` to answer questions with SQL.

`run_query` only accepts a single read-only statement (SELECT / SHOW / DESCRIBE /
EXPLAIN) against the `northwind` schema, caps the result at 100 rows and aborts
a statement that runs longer than 30 seconds. Aggregate and filter in SQL
rather than pulling large tables into the conversation.
"""


def build_server(config: Config, database: Database | None = None) -> MCPServer:
    """Create the MCP server with its tools bound to *config*."""
    db = database if database is not None else Database(config)
    hard_row_cap = 1000

    mcp = MCPServer(
        "northwind-mysql",
        version="0.1.0",
        instructions=INSTRUCTIONS,
    )

    @mcp.tool()
    async def list_tables() -> dict[str, Any]:
        """List every table and view in the Northwind schema.

        Returns the name, the kind (BASE TABLE or VIEW), the estimated row
        count and the table comment, so you can pick which table to query next.
        """
        try:
            tables = await asyncio.to_thread(db.list_tables)
        except DatabaseError as exc:
            return {"error": str(exc)}
        return {"schema": config.mysql_database, "table_count": len(tables), "tables": tables}

    @mcp.tool()
    async def describe_table(table_name: str) -> dict[str, Any]:
        """Describe one table: its columns, indexes and foreign keys.

        Use this before writing a query so the column names and types are right.
        The table name is case-insensitive and may be quoted with backticks.
        """
        name = table_name.strip().strip("`").strip()
        if not name:
            return {"error": "table_name is required"}
        try:
            described = await asyncio.to_thread(db.describe_table, name)
        except DatabaseError as exc:
            return {"error": str(exc)}
        return described

    @mcp.tool()
    async def run_query(sql: str, max_rows: int = 100) -> dict[str, Any]:
        """Run a read-only SQL query against the Northwind schema.

        Only one SELECT / SHOW / DESCRIBE / EXPLAIN statement is accepted; any
        write is rejected. The result is capped at `max_rows` rows (100 by
        default, 1000 at most) and a statement that runs longer than 30
        seconds is aborted by the server.

        Args:
            sql: The SQL statement to run.
            max_rows: Maximum number of rows to return, capped at 1000.
        """
        cap = min(max(int(max_rows), 1), hard_row_cap)
        try:
            result = await asyncio.to_thread(db.query, sql, cap)
        except UnsafeSQLError as exc:
            return {"error": f"rejected: {exc}", "sql": sql}
        except DatabaseError as exc:
            return {"error": f"mysql error: {exc}", "sql": sql}
        return result

    return mcp
