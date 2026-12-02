"""MySQL access for the Northwind MCP server.

The pool holds plain PyMySQL connections opened with the read-only account.
Queries run with a server-side execution timeout and an unbuffered cursor, so
a runaway ``LIMIT`` cannot exhaust the client's memory.
"""

from __future__ import annotations

import datetime
import decimal
import queue
from typing import Any

import pymysql
from pymysql.cursors import SSCursor

from .config import Config
from .guard import prepare_query

__all__ = ["Database", "DatabaseError"]


class DatabaseError(RuntimeError):
    """Raised when MySQL refuses or fails a statement."""


def _jsonify(value: Any) -> Any:
    """Convert a MySQL value into something the MCP layer can serialise."""
    if value is None or isinstance(value, (str, int, float, bool)):
        return value
    if isinstance(value, decimal.Decimal):
        return float(value)
    if isinstance(value, (datetime.datetime, datetime.date, datetime.time)):
        return value.isoformat()
    if isinstance(value, (bytes, bytearray, memoryview)):
        return bytes(value).hex()
    if isinstance(value, (list, tuple)):
        return [_jsonify(item) for item in value]
    if isinstance(value, dict):
        return {str(key): _jsonify(item) for key, item in value.items()}
    return str(value)


class Database:
    """A small thread-safe connection pool around PyMySQL."""

    def __init__(self, config: Config) -> None:
        self._config = config
        self._pool: queue.Queue[pymysql.Connection] = queue.Queue(maxsize=config.pool_size)

    # -- connection handling -------------------------------------------------

    def _connect(self) -> pymysql.Connection:
        return pymysql.connect(
            host=self._config.mysql_host,
            port=self._config.mysql_port,
            user=self._config.mysql_user,
            password=self._config.mysql_password,
            database=self._config.mysql_database,
            charset="utf8mb4",
            autocommit=True,
            connect_timeout=10,
            read_timeout=self._config.query_timeout_ms // 1000 + 5,
        )

    def _acquire(self) -> pymysql.Connection:
        try:
            connection = self._pool.get_nowait()
        except queue.Empty:
            return self._connect()
        return connection

    def _release(self, connection: pymysql.Connection | None, reusable: bool) -> None:
        if connection is None:
            return
        if reusable:
            try:
                self._pool.put_nowait(connection)
                return
            except queue.Full:
                pass
        try:
            connection.close()
        except Exception:  # noqa: BLE001 - closing a broken socket must not raise
            pass

    def close(self) -> None:
        while True:
            try:
                connection = self._pool.get_nowait()
            except queue.Empty:
                return
            try:
                connection.close()
            except Exception:  # noqa: BLE001
                pass

    # -- queries -------------------------------------------------------------

    def _execute(
        self, sql: str, params: tuple[Any, ...] | None = None
    ) -> tuple[list[str], list[tuple[Any, ...]]]:
        """Run *sql* and return its column names and rows."""
        connection = self._acquire()
        reusable = False
        try:
            with connection.cursor() as cursor:
                cursor.execute(sql, params or ())
                columns = [column[0] for column in (cursor.description or [])]
                rows = cursor.fetchall()
            reusable = True
            return columns, rows
        except pymysql.MySQLError as exc:
            raise DatabaseError(str(exc)) from exc
        finally:
            self._release(connection, reusable)

    def query(self, sql: str, max_rows: int) -> dict[str, Any]:
        """Run a read-only statement and return at most *max_rows* rows.

        The statement is checked by :func:`mcp_mysql.guard.prepare_query`
        before it reaches MySQL.
        """
        prepared = prepare_query(sql, max_rows)
        connection = self._acquire()
        reusable = False
        try:
            # An unbuffered cursor keeps the client-side memory bounded even
            # when the statement carries a large LIMIT of its own.
            with connection.cursor(SSCursor) as cursor:
                try:
                    cursor.execute(
                        f"SET SESSION MAX_EXECUTION_TIME = {int(self._config.query_timeout_ms)}"
                    )
                except pymysql.MySQLError:
                    # A server without MAX_EXECUTION_TIME support still works;
                    # the client-side timeout below remains in force.
                    pass
                cursor.execute(prepared.sql)
                columns = [column[0] for column in (cursor.description or [])]
                rows = cursor.fetchmany(max_rows + 1)
            reusable = True
        except pymysql.MySQLError as exc:
            raise DatabaseError(str(exc)) from exc
        finally:
            self._release(connection, reusable)

        truncated = len(rows) > max_rows
        rows = rows[:max_rows]
        return {
            "columns": columns,
            "rows": [
                {column: _jsonify(value) for column, value in zip(columns, row, strict=False)}
                for row in rows
            ],
            "row_count": len(rows),
            "truncated": truncated,
            "row_limit": max_rows,
            "sql": prepared.sql,
        }

    def list_tables(self) -> list[dict[str, Any]]:
        """List the tables and views of the configured schema."""
        sql = (
            "SELECT TABLE_NAME, TABLE_TYPE, TABLE_ROWS, TABLE_COMMENT, ENGINE "
            "FROM information_schema.TABLES "
            "WHERE TABLE_SCHEMA = %s "
            "ORDER BY TABLE_NAME"
        )
        _, rows = self._execute(sql, (self._config.mysql_database,))
        return [
            {
                "name": row[0],
                "type": row[1],
                "estimated_rows": int(row[2]) if row[2] is not None else None,
                "comment": row[3] or "",
                "engine": row[4] or "",
            }
            for row in rows
        ]

    def describe_table(self, table_name: str) -> dict[str, Any]:
        """Describe the columns, indexes and foreign keys of one table."""
        database = self._config.mysql_database
        columns_sql = (
            "SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, COLUMN_KEY, COLUMN_DEFAULT, "
            "EXTRA, COLUMN_COMMENT, ORDINAL_POSITION "
            "FROM information_schema.COLUMNS "
            "WHERE TABLE_SCHEMA = %s AND TABLE_NAME = %s "
            "ORDER BY ORDINAL_POSITION"
        )
        _, column_rows = self._execute(columns_sql, (database, table_name))
        if not column_rows:
            raise DatabaseError(f"table '{table_name}' does not exist in schema '{database}'")

        indexes_sql = (
            "SELECT INDEX_NAME, NON_UNIQUE, SEQ_IN_INDEX, COLUMN_NAME, INDEX_TYPE "
            "FROM information_schema.STATISTICS "
            "WHERE TABLE_SCHEMA = %s AND TABLE_NAME = %s "
            "ORDER BY INDEX_NAME, SEQ_IN_INDEX"
        )
        _, index_rows = self._execute(indexes_sql, (database, table_name))

        foreign_key_sql = (
            "SELECT k.COLUMN_NAME, k.REFERENCED_TABLE_NAME, k.REFERENCED_COLUMN_NAME "
            "FROM information_schema.KEY_COLUMN_USAGE k "
            "JOIN information_schema.REFERENTIAL_CONSTRAINTS c "
            "  ON c.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA "
            " AND c.CONSTRAINT_NAME = k.CONSTRAINT_NAME "
            "WHERE k.TABLE_SCHEMA = %s AND k.TABLE_NAME = %s "
            "  AND k.REFERENCED_TABLE_NAME IS NOT NULL "
            "ORDER BY k.COLUMN_NAME"
        )
        _, foreign_key_rows = self._execute(foreign_key_sql, (database, table_name))

        indexes: dict[str, dict[str, Any]] = {}
        for index_name, non_unique, _seq, column_name, index_type in index_rows:
            entry = indexes.setdefault(
                index_name,
                {"name": index_name, "unique": not non_unique, "type": index_type, "columns": []},
            )
            entry["columns"].append(column_name)

        return {
            "table": table_name,
            "schema": database,
            "columns": [
                {
                    "name": row[0],
                    "type": row[1],
                    "nullable": row[2] == "YES",
                    "key": row[3] or "",
                    "default": _jsonify(row[4]),
                    "extra": row[5] or "",
                    "comment": row[6] or "",
                    "position": row[7],
                }
                for row in column_rows
            ],
            "indexes": list(indexes.values()),
            "foreign_keys": [
                {"column": row[0], "references": f"{row[1]}.{row[2]}"} for row in foreign_key_rows
            ],
        }
