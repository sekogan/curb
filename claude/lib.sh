TOOL_NAME="claude"
IMAGE_PREFIX="curb-claude"

latest_version() {
    curl -fs --connect-timeout 3 --max-time 5 \
        https://downloads.claude.ai/claude-code-releases/latest
}

get_extra_args() {
    # Mounting a non-existent file causes podman to create a directory instead.
    [[ ! -f "${HOME}/.claude.json" ]] && echo '{}' > "${HOME}/.claude.json"
    mkdir -p "${HOME}/.claude"
    PODMAN_ARGS+=(
        -v "${HOME}/.claude.json:/home/${USER_NAME}/.claude.json:z"
        -v "${HOME}/.claude:/home/${USER_NAME}/.claude:z"
    )
}
