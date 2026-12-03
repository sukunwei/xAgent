"""Configuration for the Northwind MCP server, read from the environment.

Values come from real environment variables first and from a local ``.env``
file second, so the same code runs unchanged from a shell, from ``uv run`` and
from a container.
"""

from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path

__all__ = ["Config", "load_config"]

DEFAULT_ENV_FILE = Path(__file__).resolve().parent.parent / ".env"


@dataclass(frozen=True)
class Config:
    """Everything the server needs to know about its environment."""

    # Server
    host: str
    port: int
    auth_token: str

    # MySQL
    mysql_host: str
    mysql_port: int
    mysql_user: str
    mysql_password: str
    mysql_database: str

    # Query limits
    max_rows: int
    query_timeout_ms: int
    pool_size: int

    @property
    def server_url(self) -> str:
        return f"http://{self.host}:{self.port}/mcp"


def _read_env_file(path: Path) -> None:
    """Load ``KEY=value`` pairs from *path* into ``os.environ`` without overriding."""
    if not path.is_file():
        return
    for raw_line in path.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[len("export ") :].strip()
        key, separator, value = line.partition("=")
        if not separator:
            continue
        key = key.strip()
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
            value = value[1:-1]
        os.environ.setdefault(key, value)


def _get_int(name: str, default: int) -> int:
    raw = os.environ.get(name)
    if raw is None or not raw.strip():
        return default
    try:
        return int(raw)
    except ValueError as exc:
        raise ValueError(f"{name} must be an integer, got {raw!r}") from exc


def load_config(env_file: Path | None = None) -> Config:
    """Build a :class:`Config` from the environment, raising on missing secrets."""
    _read_env_file(env_file or DEFAULT_ENV_FILE)

    mysql_password = os.environ.get("MYSQL_PASSWORD", "").strip()
    if not mysql_password:
        raise RuntimeError("MYSQL_PASSWORD is required (put it in .env or the environment)")

    auth_token = os.environ.get("MCP_AUTH_TOKEN", "").strip()
    if not auth_token:
        raise RuntimeError("MCP_AUTH_TOKEN is required (put it in .env or the environment)")

    return Config(
        host=os.environ.get("MCP_HOST", "0.0.0.0").strip(),
        port=_get_int("MCP_PORT", 18086),
        auth_token=auth_token,
        mysql_host=os.environ.get("MYSQL_HOST", "127.0.0.1").strip(),
        mysql_port=_get_int("MYSQL_PORT", 3306),
        mysql_user=os.environ.get("MYSQL_USER", "northwind_ro").strip(),
        mysql_password=mysql_password,
        mysql_database=os.environ.get("MYSQL_DATABASE", "northwind").strip(),
        max_rows=_get_int("MCP_MAX_ROWS", 100),
        query_timeout_ms=_get_int("MCP_QUERY_TIMEOUT_MS", 30000),
        pool_size=_get_int("MCP_POOL_SIZE", 5),
    )
