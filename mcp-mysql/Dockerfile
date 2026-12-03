FROM python:3.12-slim

ENV PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    MCP_HOST=0.0.0.0 \
    MCP_PORT=18086

WORKDIR /app

# Install the package first so a source-only change does not reinstall the
# dependency tree.
COPY pyproject.toml README.md ./
COPY mcp_mysql ./mcp_mysql
RUN pip install --no-cache-dir .

# The credentials are injected by compose; nothing secret lives in the image.
EXPOSE 18086

CMD ["python", "-m", "mcp_mysql"]
