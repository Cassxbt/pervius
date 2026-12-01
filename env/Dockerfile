# Slim QNX SDP 8.0 build host for Apple Silicon (runs as linux/amd64 under Rosetta).
# Derived from gitlab.com/qnx/projects/docker-mac without the ROS2 and Python extras.
# Holds no QNX software: the SDP and Software Center live in bind-mounted host folders.
FROM ubuntu:22.04

ARG DEBIAN_FRONTEND=noninteractive
ARG USER_NAME
ARG USER_ID
ARG GROUP_ID

RUN echo 'Acquire::Retries "5";' > /etc/apt/apt.conf.d/80retries \
    && apt-get update && apt-get install -y --no-install-recommends \
      build-essential ca-certificates curl git file unzip xz-utils cpio bc rsync \
      python3 python3-venv openssh-client sudo locales libgtk-3-0 libxtst6 \
    && locale-gen en_US.UTF-8 \
    && rm -rf /var/lib/apt/lists/*

ENV LANG=en_US.UTF-8 LC_ALL=en_US.UTF-8

RUN groupadd --gid ${GROUP_ID} qnxdev 2>/dev/null || true \
    && useradd --uid ${USER_ID} --gid ${GROUP_ID} --create-home --shell /bin/bash ${USER_NAME} \
    && echo "${USER_NAME} ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/qnxdev

USER ${USER_NAME}
WORKDIR /home/${USER_NAME}
RUN echo '[ -f "$HOME/qnx800/qnxsdp-env.sh" ] && . "$HOME/qnx800/qnxsdp-env.sh" >/dev/null' >> ~/.bashrc
CMD ["/bin/bash"]
