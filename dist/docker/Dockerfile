# TokenHound container image (Story 4.7, AD-17).
#
# Built by scripts/docker-smoke.sh context, which writes the build context: the
# linux_amd64/ and linux_arm64/ binaries taken unchanged from the release archives
# after their sha256 was checked against the cosign-signed checksums.txt, and this
# directory's gitconfig. There is no RUN step, so a multi-platform build needs no
# emulation:
#
#   docker buildx build --platform linux/amd64,linux/arm64 -f dist/docker/Dockerfile \
#     --build-arg VERSION=X.Y.Z --build-arg REVISION=<commit> bin/docker
#
# The base is the Chainguard git image (git and CA certificates, no package manager),
# pinned by the digest of its multi-arch index; Dependabot proposes digest updates.
FROM cgr.dev/chainguard/git:latest@sha256:863d8fb369bc0d3104ae601b8c2e7c1682a11103a41ec46d26414377b474533c

ARG TARGETARCH
ARG VERSION
ARG REVISION

LABEL org.opencontainers.image.source="https://github.com/aiagentpro/tokenhound" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.title="tokenhound" \
      org.opencontainers.image.description="Find the AI keys your coding agents have spread, see which are live and what they cost." \
      io.modelcontextprotocol.server.name="io.github.aiagentpro/tokenhound"

COPY --chmod=0755 linux_${TARGETARCH}/tokenhound /usr/bin/tokenhound
# Root-owned and read-only: the global git config, named by GIT_CONFIG_GLOBAL so it
# holds even when the runtime overrides HOME (see gitconfig).
COPY --chmod=0444 gitconfig /etc/tokenhound.gitconfig
ENV GIT_CONFIG_GLOBAL=/etc/tokenhound.gitconfig

# The base image's nonroot user (git, uid 65532), set numerically so Kubernetes
# runAsNonRoot can check it.
USER 65532:65532
ENV HOME=/home/git
WORKDIR /src
ENTRYPOINT ["/usr/bin/tokenhound"]
