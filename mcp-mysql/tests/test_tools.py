"""Tests that run against the live Northwind database.

They are skipped when no database is configured, so the suite still runs on a
machine without MySQL.
"""

from __future__ import annotations

import json
import os
from pathlib import Path

import pytest

from mcp_mysql.config import load_config
from mcp_mysql.db import Database
from mcp_mysql.server import build_server

ENV_FILE = Path(__file__).resolve().parent.parent / ".env"


def _config_or_skip():
    if not ENV_FILE.is_file() and not os.environ.get("MYSQL_PASSWORD"):
        pytest.skip("no .env and no MYSQL_PASSWORD in the environment")
    try:
        return load_config(ENV_FILE)
    except RuntimeError as exc:
        pytest.skip(str(exc))


@pytest.fixture(scope="module")
def config():
    return _config_or_skip()


@pytest.fixture(scope="module")
def database(config):
    db = Database(config)
    yield db
    db.close()


@pytest.fixture(scope="module")
def server(config, database):
    return build_server(config, database)


def _payload(result) -> dict:
    """Pull the JSON payload out of a CallToolResult."""
    text = "".join(block.text for block in result.content if getattr(block, "text", None))
    return json.loads(text)


async def test_list_tables_returns_the_northwind_tables(server) -> None:
    payload = _payload(await server.call_tool("list_tables", {}))
    names = {table["name"] for table in payload["tables"]}
    assert payload["schema"] == "northwind"
    assert {"customers", "orders", "order_details", "products"} <= names


async def test_describe_table_returns_columns(server) -> None:
    payload = _payload(await server.call_tool("describe_table", {"table_name": "customers"}))
    columns = {column["name"]: column for column in payload["columns"]}
    assert "CustomerID" in columns
    assert columns["CustomerID"]["key"] == "PRI"
    assert any(index["name"] == "PRIMARY" for index in payload["indexes"])


async def test_describe_table_returns_foreign_keys(server) -> None:
    payload = _payload(await server.call_tool("describe_table", {"table_name": "orders"}))
    references = {fk["references"] for fk in payload["foreign_keys"]}
    assert "customers.CustomerID" in references


async def test_describe_table_reports_a_missing_table(server) -> None:
    payload = _payload(await server.call_tool("describe_table", {"table_name": "no_such_table"}))
    assert "does not exist" in payload["error"]


async def test_run_query_returns_rows(server) -> None:
    payload = _payload(
        await server.call_tool(
            "run_query", {"sql": "SELECT CompanyName FROM customers ORDER BY CustomerID"}
        )
    )
    assert payload["row_count"] == 93
    assert payload["columns"] == ["CompanyName"]
    assert payload["truncated"] is False


async def test_run_query_caps_the_row_count(server) -> None:
    payload = _payload(
        await server.call_tool(
            "run_query", {"sql": "SELECT * FROM customers LIMIT 50", "max_rows": 10}
        )
    )
    assert payload["row_count"] == 10
    assert payload["truncated"] is True


async def test_run_query_rejects_a_write(server) -> None:
    payload = _payload(
        await server.call_tool("run_query", {"sql": "DELETE FROM customers"})
    )
    assert payload["error"].startswith("rejected:")


async def test_run_query_reports_a_mysql_error(server) -> None:
    payload = _payload(
        await server.call_tool("run_query", {"sql": "SELECT * FROM no_such_table"})
    )
    assert payload["error"].startswith("mysql error:")


def test_the_database_account_cannot_write(config) -> None:
    """The MySQL account itself refuses writes, not just the guard in front of it."""
    import pymysql

    connection = pymysql.connect(
        host=config.mysql_host,
        port=config.mysql_port,
        user=config.mysql_user,
        password=config.mysql_password,
        database=config.mysql_database,
    )
    try:
        with connection.cursor() as cursor:
            with pytest.raises(pymysql.MySQLError) as excinfo:
                cursor.execute("DELETE FROM customers")
        assert "denied" in str(excinfo.value)
    finally:
        connection.close()
