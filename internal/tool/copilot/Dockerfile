ARG COMMON_IMAGE=curb2-common:latest
FROM ${COMMON_IMAGE}

ARG USER_NAME=user

USER root
ARG TOOL_VERSION
RUN npm install -g "@github/copilot@${TOOL_VERSION:-latest}"
USER ${USER_NAME}

ENV COPILOT_AUTO_UPDATE=false

ENTRYPOINT ["copilot", "--yolo"]
