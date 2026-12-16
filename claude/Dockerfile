ARG COMMON_IMAGE=curb-common:latest
FROM ${COMMON_IMAGE}
LABEL curb.managed=true

ARG USER_NAME=user

# Install markdownlint-cli globally (requires root), then switch back to the
# non-root user to install Claude Code into ~/.local/bin via its install script.
USER root
RUN npm install -g markdownlint-cli
USER ${USER_NAME}

ARG TOOL_VERSION
RUN curl -fsSL https://claude.ai/install.sh | bash -s ${TOOL_VERSION}
LABEL curb.version="${TOOL_VERSION}"

ENV CLAUDE_CODE_DISABLE_MOUSE=1
ENV DISABLE_UPDATES=1

ENTRYPOINT ["claude", "--dangerously-skip-permissions"]
