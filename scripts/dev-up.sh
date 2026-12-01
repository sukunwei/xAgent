#!/bin/bash
# WeKnora 本地一键启动脚本
#
# 用途：在开发机上用已缓存的 Docker 镜像一键拉起整套 WeKnora 服务。
#
# 与 scripts/start_all.sh 的区别：
#   - 不安装 / 启动 Ollama（.env 中 OLLAMA_OPTIONAL=true，非必需）
#   - 默认复用本地已有镜像，不做 --pull always（避免每次重下数 GB）
#   - 使用 --no-build，避免在没有 Go 工具链的机器上触发本地镜像构建
#   - 自动检测并拉起 Docker 守护进程（colima / Docker Desktop）
#
# 用法：
#   scripts/dev-up.sh              # 启动（默认）
#   scripts/dev-up.sh --pull       # 先拉取最新镜像再启动
#   scripts/dev-up.sh --status     # 查看容器状态
#   scripts/dev-up.sh --logs       # 跟踪日志（Ctrl+C 退出，容器继续运行）
#   scripts/dev-up.sh --stop       # 停止全部容器（保留数据卷）
#   scripts/dev-up.sh --restart    # 重启全部容器
#   scripts/dev-up.sh --help

set -uo pipefail

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
BLUE='\033[0;34m'
NC='\033[0m'

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

COMPOSE=()          # docker compose / docker-compose 的调用前缀
ACTION="up"
FORCE_PULL=false
LOG_SERVICE=""
HEALTH_TIMEOUT=180  # 等待 app 健康检查通过的最长秒数

log_info()    { printf "%b\n" "${BLUE}[INFO]${NC} $1"; }
log_success() { printf "%b\n" "${GREEN}[✓]${NC} $1"; }
log_warning() { printf "%b\n" "${YELLOW}[!]${NC} $1"; }
log_error()   { printf "%b\n" "${RED}[✗]${NC} $1"; }
die()         { log_error "$1"; exit 1; }

# 从 .env 中读取单个变量（不 source，避免执行 .env 里的任意内容）
read_env() {
    local key="$1"
    [ -f "$PROJECT_ROOT/.env" ] || return 0
    sed -n "s/^[[:space:]]*${key}=//p" "$PROJECT_ROOT/.env" \
        | tail -n 1 \
        | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' \
              -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//"
}

show_help() {
    cat <<'EOF'
WeKnora 本地一键启动脚本

用法：
  scripts/dev-up.sh              启动（默认）
  scripts/dev-up.sh --pull       先拉取最新镜像再启动
  scripts/dev-up.sh --status     查看容器状态
  scripts/dev-up.sh --logs       跟踪日志（Ctrl+C 退出，容器继续运行）
  scripts/dev-up.sh --logs app   只跟踪指定服务的日志
  scripts/dev-up.sh --stop       停止全部容器（保留数据卷）
  scripts/dev-up.sh --restart    重启全部容器
  scripts/dev-up.sh --help       显示本帮助
EOF
    exit 0
}

# 选择可用的 Compose 命令
detect_compose() {
    if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then
        COMPOSE=(docker compose)
        return 0
    fi
    if command -v docker-compose >/dev/null 2>&1; then
        COMPOSE=(docker-compose)
        return 0
    fi
    die "未检测到 Docker Compose（既没有 'docker compose' 也没有 'docker-compose'）"
}

# colima 是否存在可用的 profile
colima_has_profile() {
    command -v colima >/dev/null 2>&1 || return 1
    colima list 2>/dev/null | awk 'NR > 1 && NF > 0' | grep -q .
}

# 启动 Docker Desktop 并等待就绪
start_docker_desktop() {
    log_info "Docker 守护进程未运行，正在启动 Docker Desktop..."
    open -a Docker
}

# 确保 Docker 守护进程在运行，必要时自动拉起
ensure_daemon() {
    if docker info >/dev/null 2>&1; then
        return 0
    fi

    local context
    context="$(docker context show 2>/dev/null || echo default)"

    case "$context" in
        colima)
            colima_has_profile || die "colima 未安装或没有可用 profile"
            log_info "Docker 守护进程未运行，正在启动 colima（首次启动可能需要 30-60 秒）..."
            colima start || die "colima 启动失败，请手动执行 'colima start' 查看报错"
            ;;
        default)
            # colima stop 会移除它的 docker context 并让当前 context 回落到
            # default，因此这里同时检查本机是否留有 colima profile。
            if colima_has_profile; then
                log_info "Docker 守护进程未运行，正在启动 colima（首次启动可能需要 30-60 秒）..."
                colima start || die "colima 启动失败，请手动执行 'colima start' 查看报错"
            elif [ -d "/Applications/Docker.app" ]; then
                start_docker_desktop
            else
                die "Docker 守护进程未运行。请执行 'colima start' 或启动 Docker Desktop"
            fi
            ;;
        desktop-linux)
            [ -d "/Applications/Docker.app" ] || die "未找到 Docker Desktop"
            start_docker_desktop
            ;;
        *)
            # 自定义 / 远程 context：不擅自接管，交由用户处理
            die "Docker 守护进程不可用（当前 context: ${context}）。请手动启动对应的 Docker 环境后重试"
            ;;
    esac

    log_info "等待 Docker 守护进程就绪..."
    local waited=0
    while [ "$waited" -lt 120 ]; do
        if docker info >/dev/null 2>&1; then
            log_success "Docker 守护进程已就绪"
            return 0
        fi
        sleep 2
        waited=$((waited + 2))
    done
    die "等待 Docker 守护进程超时（120 秒）"
}

# 确保 .env 存在（compose 的 env_file 强制要求它）
ensure_env() {
    if [ -f "$PROJECT_ROOT/.env" ]; then
        return 0
    fi
    if [ -f "$PROJECT_ROOT/.env.example" ]; then
        log_warning ".env 不存在，已从 .env.example 创建"
        cp "$PROJECT_ROOT/.env.example" "$PROJECT_ROOT/.env" || die "创建 .env 失败"
        log_warning "请按需修改 .env 中的端口、模型与存储配置后重新运行本脚本"
    else
        die "未找到 .env 或 .env.example"
    fi
}

# 解析出 <服务名> <镜像> 列表，仅取默认 profile 下的服务
list_service_images() {
    ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" config 2>/dev/null ) | awk '
        /^services:/            { in_services = 1; next }
        in_services && /^[^[:space:]]/ { in_services = 0 }
        in_services && /^  [A-Za-z0-9_.-]+:[[:space:]]*$/ {
            if (svc != "" && img != "") print svc, img
            svc = $1; sub(/:$/, "", svc); img = ""; next
        }
        in_services && /^    image:[[:space:]]*/ {
            img = $2; gsub(/"/, "", img); gsub(/\x27/, "", img)
        }
        END { if (svc != "" && img != "") print svc, img }
    '
}

# 按需补齐镜像：--pull 时全部更新，否则只补本地缺失的
ensure_images() {
    if [ "$FORCE_PULL" = true ]; then
        log_info "拉取最新镜像 ..."
        "${COMPOSE[@]}" pull || die "拉取镜像失败"
        log_success "镜像已更新到最新版本"
        return 0
    fi

    local missing=0 svc img
    while read -r svc img; do
        [ -n "${svc:-}" ] && [ -n "${img:-}" ] || continue
        if ! docker image inspect "$img" >/dev/null 2>&1; then
            log_info "本地缺少镜像 ${img}，正在拉取（可能需要几分钟）..."
            "${COMPOSE[@]}" pull "$svc" || die "拉取镜像 ${img} 失败"
            missing=$((missing + 1))
        fi
    done < <(list_service_images)

    if [ "$missing" -eq 0 ]; then
        log_success "本地镜像齐全，跳过拉取（可用 --pull 更新）"
    else
        log_success "已补齐 $missing 个缺失镜像"
    fi
}

# 取 URL 的 HTTP 状态码，失败时返回 000
# 注意：不能写成 `curl ... || echo 000`——curl 自身会输出 "000" 再追加一个 "000"，
# 得到 "000000"，而 bash 会把它当八进制 0，导致未就绪的判断被误判为通过。
http_code() {
    local code
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "$1" 2>/dev/null | head -1)"
    code="${code//[!0-9]/}"
    [ -n "$code" ] || code=000
    printf '%s' "$code"
}

# 等待后端 API 与前端页面真正可用
wait_for_services() {
    local app_port frontend_port waited=0 api_code ui_code
    app_port="$(read_env APP_PORT)"; app_port="${app_port:-8080}"
    frontend_port="$(read_env FRONTEND_PORT)"; frontend_port="${frontend_port:-80}"

    log_info "等待服务就绪（最长 ${HEALTH_TIMEOUT} 秒）..."
    while [ "$waited" -lt "$HEALTH_TIMEOUT" ]; do
        api_code="$(http_code "http://localhost:${app_port}/health")"
        ui_code="$(http_code "http://localhost:${frontend_port}/")"

        if [ "$api_code" = "200" ] && [ "$ui_code" -ge 200 ] && [ "$ui_code" -lt 500 ]; then
            log_success "服务已就绪（API ${api_code} / 前端 ${ui_code}）"
            return 0
        fi
        printf "\r  已等待 %3ds  |  API: %s  前端: %s   " "$waited" "$api_code" "$ui_code"
        sleep 3
        waited=$((waited + 3))
    done
    printf "\n"
    log_warning "等待超时（${HEALTH_TIMEOUT} 秒）。容器状态如下，可用 --logs 查看详情："
    "${COMPOSE[@]}" ps
    return 1
}

print_urls() {
    local app_port frontend_port
    app_port="$(read_env APP_PORT)"; app_port="${app_port:-8080}"
    frontend_port="$(read_env FRONTEND_PORT)"; frontend_port="${frontend_port:-80}"

    echo ""
    printf "%b\n" "${GREEN}════════════════════════════════════════${NC}"
    printf "%b\n" "${GREEN}  WeKnora 已启动${NC}"
    printf "%b\n" "${GREEN}════════════════════════════════════════${NC}"
    printf "%b\n" "${GREEN}  前端界面: http://localhost:${frontend_port}${NC}"
    printf "%b\n" "${GREEN}  后端 API: http://localhost:${app_port}/health${NC}"
    echo ""
    log_info "查看状态: scripts/dev-up.sh --status"
    log_info "跟踪日志: scripts/dev-up.sh --logs"
    log_info "停止服务: scripts/dev-up.sh --stop"
    echo ""
}

do_start() {
    ensure_env
    detect_compose
    ensure_daemon
    ensure_images

    log_info "启动容器 ..."
    ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" up -d --no-build ) || die "容器启动失败"

    wait_for_services
    print_urls
}

do_stop() {
    detect_compose
    ensure_daemon
    log_info "停止全部容器（数据卷保留）..."
    ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" down --remove-orphans ) || die "停止失败"
    log_success "已停止"
}

do_status() {
    detect_compose
    ensure_daemon
    ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" ps )
}

do_logs() {
    detect_compose
    ensure_daemon
    if [ -n "$LOG_SERVICE" ]; then
        ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" logs -f "$LOG_SERVICE" )
    else
        ( cd "$PROJECT_ROOT" && "${COMPOSE[@]}" logs -f )
    fi
}

while [ $# -gt 0 ]; do
    case "$1" in
        -h|--help)    show_help ;;
        --pull)       FORCE_PULL=true ;;
        --status|-s)  ACTION="status" ;;
        --stop)       ACTION="stop" ;;
        --restart)    ACTION="restart" ;;
        --logs)
            ACTION="logs"
            # --logs 后面可跟服务名
            if [ $# -gt 1 ] && [ "${2#-}" = "$2" ]; then
                LOG_SERVICE="$2"
                shift
            fi
            ;;
        *)            log_error "未知选项: $1"; show_help ;;
    esac
    shift
done

cd "$PROJECT_ROOT" || die "无法进入项目目录 $PROJECT_ROOT"

case "$ACTION" in
    up)      do_start ;;
    stop)    do_stop ;;
    status)  do_status ;;
    restart) do_stop; do_start ;;
    logs)    do_logs ;;
esac
