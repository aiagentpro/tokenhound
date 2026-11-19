# Agent baseline image for claude-code (Story 4.20). Built by `bench agent-baseline`
# with --build-arg BASE_IMAGE=<agents.claude-code.base_image from tools.lock>, a base
# pinned by digest. The CLI comes from package-lock.json (every tarball pinned by
# integrity) through npm ci. git is the only extra tool: the agent needs it to
# read the history of the repository it is asked about.
ARG BASE_IMAGE
FROM ${BASE_IMAGE}
RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/*
WORKDIR /opt/agent
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --no-audit --no-fund \
 && ln -s /opt/agent/node_modules/.bin/claude /usr/local/bin/claude
# The harness runs the container as this user with HOME=/home/dev.
USER node
ENTRYPOINT ["claude"]
