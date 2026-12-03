"""Run the Northwind MCP server over Streamable HTTP.

The endpoint is protected by a bearer token, because it binds to a routable
address so that a WeKnora container can reach it through ``host.docker.internal``.
"""

from __future__ import annotations

import hmac
import logging

import uvicorn
from starlette.datastructures import Headers
from starlette.responses import JSONResponse
from starlette.types import ASGIApp, Receive, Scope, Send

from .config import load_config
from .server import build_server

__all__ = ["BearerAuthMiddleware", "create_app", "main"]

logger = logging.getLogger(__name__)


class BearerAuthMiddleware:
    """Reject requests that do not carry the expected bearer token."""

    def __init__(self, app: ASGIApp, token: str) -> None:
        self.app = app
        self.token = token

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http":
            await self.app(scope, receive, send)
            return

        headers = Headers(scope=scope)
        provided = headers.get("authorization", "")
        expected = f"Bearer {self.token}"
        if not hmac.compare_digest(provided, expected):
            response = JSONResponse(
                {"error": "unauthorized: a valid bearer token is required"},
                status_code=401,
                headers={"WWW-Authenticate": "Bearer"},
            )
            await response(scope, receive, send)
            return

        await self.app(scope, receive, send)


def create_app(config=None):
    """Build the ASGI application the server runs."""
    config = config or load_config()
    mcp = build_server(config)
    app = mcp.streamable_http_app(
        streamable_http_path="/mcp",
        stateless_http=True,
        # Binding to a routable address is what lets a WeKnora container reach
        # this server; the DNS-rebinding guard only applies to loopback hosts.
        host=config.host,
    )
    return BearerAuthMiddleware(app, config.auth_token)


def main() -> None:
    logging.basicConfig(
        level=logging.INFO,
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
    )
    config = load_config()
    logger.info(
        "starting northwind MCP server on %s:%s (database=%s, user=%s)",
        config.host,
        config.port,
        config.mysql_database,
        config.mysql_user,
    )
    uvicorn.run(create_app(config), host=config.host, port=config.port, log_level="info")


if __name__ == "__main__":
    main()
