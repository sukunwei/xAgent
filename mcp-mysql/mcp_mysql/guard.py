"""SQL guards for the read-only query tool.

The MySQL account itself only holds ``SELECT`` on the target schema, so this
module is defence in depth: it rejects obviously unsafe statements before they
reach the server and gives the caller a readable error instead of a MySQL
``1142 command denied``.

Everything here is pure so it can be unit tested without a database.
"""

from __future__ import annotations

import re
from dataclasses import dataclass

import sqlparse
from sqlparse.tokens import Keyword, Number

__all__ = [
    "PreparedQuery",
    "UnsafeSQLError",
    "prepare_query",
    "strip_comments",
]

# Statement verbs the tool is allowed to run.
_ALLOWED_VERBS = frozenset({"SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN"})

# Verbs sqlparse recognises but that must never reach the server.
_BLOCKED_VERBS = frozenset(
    {
        "INSERT",
        "UPDATE",
        "DELETE",
        "REPLACE",
        "CREATE",
        "ALTER",
        "DROP",
        "TRUNCATE",
        "GRANT",
        "REVOKE",
        "SET",
        "USE",
        "CALL",
        "LOAD",
        "RENAME",
        "LOCK",
        "UNLOCK",
        "PREPARE",
        "EXECUTE",
        "DEALLOCATE",
        "HANDLER",
        "START",
        "COMMIT",
        "ROLLBACK",
        "SAVEPOINT",
        "ANALYZE",
        "OPTIMIZE",
        "REPAIR",
        "CHECK",
        "FLUSH",
        "KILL",
        "RESET",
        "INSTALL",
        "UNINSTALL",
        "SHUTDOWN",
    }
)

# Patterns checked against a copy of the SQL with string literals masked out.
_FORBIDDEN_PATTERNS: tuple[tuple[re.Pattern[str], str], ...] = (
    (
        re.compile(r"\bINTO\s+(OUT|DUMP)FILE\b", re.I),
        "INTO OUTFILE/DUMPFILE writes to the server filesystem",
    ),
    (re.compile(r"\bFOR\s+UPDATE\b", re.I), "FOR UPDATE takes row locks"),
    (re.compile(r"\bLOCK\s+IN\s+SHARE\s+MODE\b", re.I), "LOCK IN SHARE MODE takes row locks"),
)

# Single- or double-quoted literals. Backticked names are identifiers, not literals.
_LITERAL_RE = re.compile(r"'(?:[^'\\]|\\.|'')*'|\"(?:[^\"\\]|\\.|\"\")*\"")

# The first word of a statement, ignoring leading parentheses.
_LEADING_WORD_RE = re.compile(r"\(*\s*([A-Za-z_]+)")


class UnsafeSQLError(ValueError):
    """Raised when a statement is not a single read-only query."""


def strip_comments(sql: str) -> str:
    """Remove ``--``/``#``/``/* */`` comments so the rest of the checks see clean SQL."""
    return sqlparse.format(sql, strip_comments=True).strip()


def _mask_literals(sql: str) -> str:
    """Blank out quoted string literals, keeping the length so offsets stay valid."""
    return _LITERAL_RE.sub(lambda m: " " * len(m.group(0)), sql)


def _first_word(sql: str) -> str:
    match = _LEADING_WORD_RE.match(sql)
    return match.group(1).upper() if match else ""


def _resolve_verb(statement) -> str:
    """Return the statement's leading verb, or raise if it is not read-only."""
    statement_type = statement.get_type()
    if statement_type == "SELECT":
        return "SELECT"
    if statement_type in _BLOCKED_VERBS:
        raise UnsafeSQLError(
            f"{statement_type} is not allowed; this tool only runs read-only queries"
        )

    # sqlparse reports UNKNOWN for SHOW / DESCRIBE / EXPLAIN and for
    # parenthesised statements, so fall back to the leading keyword.
    word = _first_word(_mask_literals(str(statement).strip()))
    if word in _ALLOWED_VERBS:
        return word

    if word == "" and str(statement).strip().startswith("("):
        # A parenthesised statement such as "(SELECT 1)".
        inner = str(statement).strip().strip("()").strip()
        inner_word = _first_word(_mask_literals(inner))
        if inner_word in _ALLOWED_VERBS:
            return inner_word

    raise UnsafeSQLError(
        f"'{word or 'unknown'}' is not a read-only statement; "
        "only SELECT / SHOW / DESCRIBE / EXPLAIN are allowed"
    )


def _find_top_level_limit(statement) -> tuple[int, int] | None:
    """Return the indices of a top-level ``LIMIT`` keyword and its value token."""
    tokens = statement.tokens
    for index, token in enumerate(tokens):
        if token.ttype is Keyword and token.value.upper() == "LIMIT":
            for value_index in range(index + 1, len(tokens)):
                candidate = tokens[value_index]
                if candidate.is_whitespace:
                    continue
                return index, value_index
            return index, index
    return None


def _rewrite_limit(sql: str, statement, limit: int) -> str:
    """Force the top-level ``LIMIT`` of a statement to *limit*.

    Only the plain ``LIMIT <integer>`` form is rewritten. Anything else
    (``LIMIT a, b``, ``LIMIT ?``, a limit nested in a subquery) is left alone
    and bounded by the row cap applied to the returned rows instead.
    """
    found = _find_top_level_limit(statement)
    if found is None:
        return sql
    _, value_index = found
    if value_index >= len(statement.tokens):
        return sql
    value_token = statement.tokens[value_index]
    if value_token.ttype is not Number.Integer:
        return sql

    tokens = list(statement.tokens)
    tokens[value_index] = sqlparse.sql.Token(Number.Integer, str(limit))
    return "".join(token.value for token in tokens)


@dataclass(frozen=True)
class PreparedQuery:
    """The statement that will be executed, plus what the guard did to it."""

    sql: str
    limit: int | None
    original_limit: int | None


def prepare_query(sql: str, max_rows: int) -> PreparedQuery:
    """Validate *sql* and return the statement that will actually be executed.

    Raises :class:`UnsafeSQLError` when the statement is not a single read-only
    query.

    A SELECT is given a ``LIMIT`` of ``max_rows + 1``. The extra row is what
    lets the caller tell "there are exactly *max_rows* rows" apart from "there
    are more", so a truncated answer is never mistaken for a complete one.
    """
    if not sql or not sql.strip():
        raise UnsafeSQLError("the query is empty")

    cleaned = strip_comments(sql)
    masked = _mask_literals(cleaned)

    masked_statements = sqlparse.parse(masked)
    if not masked_statements:
        raise UnsafeSQLError("the query could not be parsed")
    if len(masked_statements) > 1:
        raise UnsafeSQLError("only one statement may be executed at a time")

    # The statement we work on keeps its string literals; only the pattern
    # checks above look at the masked copy.
    statement = sqlparse.parse(cleaned)[0]
    verb = _resolve_verb(statement)

    for pattern, reason in _FORBIDDEN_PATTERNS:
        if pattern.search(masked):
            raise UnsafeSQLError(reason)

    if verb != "SELECT":
        return PreparedQuery(sql=cleaned, limit=None, original_limit=None)

    found = _find_top_level_limit(statement)
    original_limit: int | None = None
    if found is not None:
        _, value_index = found
        if value_index < len(statement.tokens):
            value_token = statement.tokens[value_index]
            if value_token.ttype is Number.Integer:
                try:
                    original_limit = int(value_token.value)
                except ValueError:
                    original_limit = None

    effective_limit = max_rows + 1
    if original_limit is None:
        # Either there is no LIMIT at all, or it is one this guard cannot
        # rewrite (``LIMIT a, b``, ``LIMIT ?``). Appending is safe only in the
        # first case.
        if found is None:
            cleaned = f"{cleaned.rstrip().rstrip(';').rstrip()} LIMIT {effective_limit}"
        return PreparedQuery(sql=cleaned, limit=effective_limit, original_limit=original_limit)

    if original_limit <= max_rows:
        # The caller's own limit is already within the cap; leave it alone.
        return PreparedQuery(sql=cleaned, limit=original_limit, original_limit=original_limit)

    # Rebuild from `cleaned`, not `masked`, so string literals survive.
    cleaned = _rewrite_limit(cleaned, statement, effective_limit)
    return PreparedQuery(sql=cleaned, limit=effective_limit, original_limit=original_limit)
