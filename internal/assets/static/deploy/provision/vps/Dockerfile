# Dockerfile for Ubuntu 26
FROM ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd

# Avoid interactive prompts during build
ENV DEBIAN_FRONTEND=noninteractive

# Pipefail for the chpasswd pipeline below (hadolint DL4006)
SHELL ["/bin/bash", "-o", "pipefail", "-c"]

# Install OpenSSH Server and Python (needed for Ansible)
# hadolint ignore=DL3008
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
    openssh-server \
    python3 \
    python3-apt \
    sudo \
    ca-certificates \
    curl \
    gnupg \
    lsb-release && \
    rm -rf /var/lib/apt/lists/*

# Generate SSH host keys and privilege separation directory
RUN ssh-keygen -A && mkdir -p /run/sshd

# Create non-root test user with sudo access
RUN useradd -m -s /bin/bash testuser && \
    echo 'testuser:testpassword123' | chpasswd && \
    echo 'testuser ALL=(ALL) NOPASSWD:ALL' >> /etc/sudoers

# Configure SSH
RUN mkdir -p /home/testuser/.ssh && \
    chown testuser:testuser /home/testuser/.ssh && \
    chmod 700 /home/testuser/.ssh && \
    sed -i 's/#PermitRootLogin prohibit-password/PermitRootLogin yes/' /etc/ssh/sshd_config && \
    sed -i 's/#PasswordAuthentication yes/PasswordAuthentication yes/' /etc/ssh/sshd_config

# Expose SSH port
EXPOSE 22
EXPOSE 77

# Default to non-root user (override with --user root for sshd)
# hadolint ignore=DL3066
USER testuser

# Start SSH service
CMD ["/usr/sbin/sshd", "-D", "-p", "22"]
