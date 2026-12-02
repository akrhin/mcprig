# Образ агентской ячейки: node (для opencode) + python3 (mcprig и стенд) + git
# (origin чекаута смотрит в Gitea мира; в песочнице записи идут через gitea-mcp).
# Тег agentbench:1; пересборка — `bench.py run --rebuild-image` (или docker build вручную).
FROM node:24-bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends python3 ca-certificates curl git \
    && rm -rf /var/lib/apt/lists/*

# node → bench (uid 1000): под rootless Docker контейнер всё равно стартует root-ом
# (это uid хоста), но образ остаётся непривилегированным для rootful-хостов
RUN groupmod -n bench node && usermod -l bench -d /home/bench -m node \
    && mkdir -p /opt/agentbench /opt/bin /work \
    && chown -R bench:bench /work

ENV PATH=/opt/bin:/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin \
    PYTHONPATH=/opt/agentbench \
    PYTHONDONTWRITEBYTECODE=1

WORKDIR /work
USER bench
