TOOL_NAME="copilot"
IMAGE_PREFIX="curb-copilot"

latest_version() {
    curl -fs --connect-timeout 3 --max-time 5 \
        https://registry.npmjs.org/-/package/@github/copilot/dist-tags |
        sed -n 's/.*"latest" *: *"\([^"]*\)".*/\1/p'
}

get_extra_args() {
    # Mounting a non-existent directory causes podman to create it as root.
    mkdir -p "${HOME}/.copilot"
    PODMAN_ARGS+=(-v "${HOME}/.copilot:/home/${USER_NAME}/.copilot:z")
}
