FROM mcr.microsoft.com/devcontainers/go:1.27

# Pin all versions for reproducibility.
# SOPS/AGE/ANSIBLE_CORE mirror the canonical control-node manifest
# (internal/assets/static/mise.toml); the rest mirror the dev toolchain
# (mise.dev.toml). internal/control drift guards fail the build on any
# divergence (TestCanonicalMatchesDevcontainerPins,
# TestDevMiseMatchesDevcontainerTools).
ARG MAGE_VERSION=1.17.2
ARG SVU_VERSION=3.4.1
ARG AGE_VERSION=1.3.2
ARG SOPS_VERSION=3.13.3
ARG GORELEASER_VERSION=2.4.8
ARG GOLANGCI_LINT_VERSION=2.15.0
ARG PRETTIER_VERSION=3.4.2
ARG YAMLLINT_VERSION=1.35.1
ARG ANSIBLE_CORE_VERSION=2.19.3
ARG ANSIBLE_LINT_VERSION=24.10.0
ARG RESTIC_VERSION=0.17.3
ARG SHELLCHECK_VERSION=0.10.0

# Remove problematic yarn repository from base image
RUN rm -f /etc/apt/sources.list.d/yarn.list /etc/apt/sources.list.d/*yarn* 2>/dev/null || true

# Install system dependencies
RUN apt-get update && apt-get install -y --no-install-recommends \
    curl \
    wget \
    tar \
    gzip \
    python3 \
    python3-pip \
    nodejs \
    npm \
    docker.io \
    && rm -rf /var/lib/apt/lists/*

# Install Docker Compose v2
RUN mkdir -p /usr/local/lib/docker/cli-plugins \
    && curl -SL "https://github.com/docker/compose/releases/download/v2.29.2/docker-compose-linux-x86_64" -o /usr/local/lib/docker/cli-plugins/docker-compose \
    && chmod +x /usr/local/lib/docker/cli-plugins/docker-compose

# Install shellcheck (binary release)
RUN wget -qO- "https://github.com/koalaman/shellcheck/releases/download/v${SHELLCHECK_VERSION}/shellcheck-v${SHELLCHECK_VERSION}.linux.x86_64.tar.xz" \
    | tar -xJ -C /tmp \
    && mv /tmp/shellcheck-v${SHELLCHECK_VERSION}/shellcheck /usr/local/bin/ \
    && rm -rf /tmp/shellcheck-v${SHELLCHECK_VERSION}

# Install restic (binary release)
RUN wget -qO- "https://github.com/restic/restic/releases/download/v${RESTIC_VERSION}/restic_${RESTIC_VERSION}_linux_amd64.bz2" \
    | bunzip2 > /usr/local/bin/restic \
    && chmod +x /usr/local/bin/restic

# Install age (binary release)
RUN wget -qO- "https://github.com/FiloSottile/age/releases/download/v${AGE_VERSION}/age-v${AGE_VERSION}-linux-amd64.tar.gz" \
    | tar -xz -C /tmp \
    && mv /tmp/age/age /usr/local/bin/ \
    && mv /tmp/age/age-keygen /usr/local/bin/ \
    && rm -rf /tmp/age

# Install SOPS (binary release)
RUN wget -qO /usr/local/bin/sops "https://github.com/getsops/sops/releases/download/v${SOPS_VERSION}/sops-v${SOPS_VERSION}.linux.amd64" \
    && chmod +x /usr/local/bin/sops

# Install GoReleaser (binary release)
RUN wget -qO- "https://github.com/goreleaser/goreleaser/releases/download/v${GORELEASER_VERSION}/goreleaser_Linux_x86_64.tar.gz" \
    | tar -xz -C /usr/local/bin goreleaser

# Install Go tools (versions guarded against mise.dev.toml pins by
# internal/control tests)
RUN go install github.com/magefile/mage@v${MAGE_VERSION} \
    && go install github.com/caarlos0/svu/v3@v${SVU_VERSION} \
    && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v${GOLANGCI_LINT_VERSION}

# Fix Go module cache permissions for vscode user
RUN chown -R vscode:golang /go \
    && chmod -R 775 /go

# Install pipx for isolated Python tool installations
RUN apt-get update && apt-get install -y --no-install-recommends pipx && rm -rf /var/lib/apt/lists/*

# Install Python tools using pipx (isolated environments)
ENV PIPX_HOME=/opt/pipx
ENV PIPX_BIN_DIR=/usr/local/bin

ENV PATH="/home/vscode/.local/bin:${PATH}"
RUN pipx ensurepath \
    && pipx install yamllint==${YAMLLINT_VERSION} \
    && pipx install ansible-core==${ANSIBLE_CORE_VERSION} \
    && pipx install ansible-lint==${ANSIBLE_LINT_VERSION}

# Install Prettier globally
RUN npm install -g prettier@${PRETTIER_VERSION}

# Verify all installations
RUN echo "Verifying installations..." \
    && mage --version \
    && svu --version \
    && age --version \
    && sops --version \
    && goreleaser --version \
    && golangci-lint --version \
    && prettier --version \
    && yamllint --version \
    && ansible --version \
    && restic version \
    && shellcheck --version \
    && echo "All tools verified successfully"

# Switch to non-root user
USER vscode

# Set working directory
WORKDIR /workspace
