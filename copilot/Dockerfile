ARG COMMON_IMAGE=curb-common:latest
FROM ${COMMON_IMAGE}
LABEL curb.managed=true

ARG USER_NAME=user

USER root
ARG TOOL_VERSION
RUN npm install -g "@github/copilot@${TOOL_VERSION:-latest}"
LABEL curb.version="${TOOL_VERSION}"
USER ${USER_NAME}

ENV COPILOT_AUTO_UPDATE=false

ENTRYPOINT ["copilot", "--yolo"]
