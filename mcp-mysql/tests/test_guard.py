"""Tests for the read-only SQL guards."""

from __future__ import annotations

import pytest

from mcp_mysql.guard import UnsafeSQLError, prepare_query, strip_comments


@pytest.mark.parametrize(
    "sql",
    [
        "SELECT 1",
        "select * from customers",
        "SELECT c.CompanyName, o.OrderDate FROM customers c "
        "JOIN orders o ON o.CustomerID = c.CustomerID",
        "WITH recent AS (SELECT * FROM orders WHERE OrderDate > '1997-01-01') SELECT * FROM recent",
        "SHOW TABLES",
        "DESCRIBE customers",
        "EXPLAIN SELECT * FROM customers",
        "(SELECT 1)",
        "SELECT 'a;b' AS s",
        "SELECT * FROM customers WHERE CompanyName = 'Acme; Ltd'",
        "SELECT 1 -- trailing comment",
    ],
)
def test_read_only_statements_are_accepted(sql: str) -> None:
    prepare_query(sql, max_rows=100)


@pytest.mark.parametrize(
    "sql",
    [
        "INSERT INTO customers VALUES ('a', 'b')",
        "UPDATE customers SET CompanyName = 'x'",
        "DELETE FROM customers",
        "DROP TABLE customers",
        "TRUNCATE TABLE customers",
        "GRANT ALL ON northwind.* TO 'x'@'%'",
        "SET GLOBAL max_execution_time = 0",
        "USE mysql",
        "CALL some_procedure()",
        "LOAD DATA INFILE 'x' INTO TABLE customers",
        "WITH c AS (SELECT 1) DELETE FROM customers",
    ],
)
def test_write_statements_are_rejected(sql: str) -> None:
    with pytest.raises(UnsafeSQLError):
        prepare_query(sql, max_rows=100)


def test_multiple_statements_are_rejected() -> None:
    with pytest.raises(UnsafeSQLError):
        prepare_query("SELECT 1; SELECT 2", max_rows=100)


def test_empty_query_is_rejected() -> None:
    with pytest.raises(UnsafeSQLError):
        prepare_query("   ", max_rows=100)


def test_select_gets_a_limit_appended() -> None:
    prepared = prepare_query("SELECT * FROM customers", max_rows=100)
    assert prepared.sql.endswith("LIMIT 101")
    assert prepared.limit == 101


def test_existing_limit_within_the_cap_is_kept() -> None:
    prepared = prepare_query("SELECT * FROM customers LIMIT 5", max_rows=100)
    assert prepared.sql.endswith("LIMIT 5")
    assert prepared.original_limit == 5


def test_oversized_limit_is_capped() -> None:
    prepared = prepare_query("SELECT * FROM order_details LIMIT 10000000", max_rows=100)
    assert prepared.sql.rstrip().endswith("LIMIT 101")
    assert prepared.original_limit == 10000000


def test_limit_inside_a_subquery_does_not_count_as_top_level() -> None:
    prepared = prepare_query("SELECT * FROM (SELECT 1 LIMIT 1) AS x", max_rows=100)
    assert prepared.sql.rstrip().endswith("LIMIT 101")


def test_string_literals_survive_the_limit_rewrite() -> None:
    prepared = prepare_query("SELECT 'keep me' AS s FROM customers LIMIT 10000000", max_rows=100)
    assert "'keep me'" in prepared.sql
    assert prepared.sql.rstrip().endswith("LIMIT 101")


def test_into_outfile_is_rejected() -> None:
    with pytest.raises(UnsafeSQLError):
        prepare_query("SELECT * FROM customers INTO OUTFILE '/tmp/x.csv'", max_rows=100)


def test_for_update_is_rejected() -> None:
    with pytest.raises(UnsafeSQLError):
        prepare_query("SELECT * FROM customers FOR UPDATE", max_rows=100)


def test_a_literal_mentioning_for_update_is_allowed() -> None:
    prepare_query("SELECT 'for update' AS note FROM customers", max_rows=100)


def test_trailing_semicolon_is_removed_before_appending_a_limit() -> None:
    prepared = prepare_query("SELECT * FROM customers;", max_rows=100)
    assert ";" not in prepared.sql
    assert prepared.sql.endswith("LIMIT 101")


def test_a_non_select_keeps_its_own_shape() -> None:
    prepared = prepare_query("SHOW TABLES", max_rows=100)
    assert prepared.sql == "SHOW TABLES"
    assert prepared.limit is None


def test_strip_comments_removes_both_comment_styles() -> None:
    assert strip_comments("SELECT 1 -- note\n") == "SELECT 1"
    assert strip_comments("SELECT 1 /* note */") == "SELECT 1"
