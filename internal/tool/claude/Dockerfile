ARG COMMON_IMAGE=curb2-common:latest
FROM ${COMMON_IMAGE}

ARG USER_NAME=user

USER root
RUN npm install -g markdownlint-cli
USER ${USER_NAME}

ENV PATH="/home/${USER_NAME}/.local/bin:${PATH}"

ARG TOOL_VERSION
RUN curl -fsSL https://claude.ai/install.sh | bash -s ${TOOL_VERSION}

ENV CLAUDE_CODE_DISABLE_MOUSE=1
ENV CLAUDE_CODE_DISABLE_AGENT_VIEW=1
ENV DISABLE_UPDATES=1

ENTRYPOINT ["claude", "--dangerously-skip-permissions"]
