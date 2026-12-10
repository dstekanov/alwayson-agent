# Optional baked actor image for registries ATE can pull.
# Live Prompt 03A proof uses public python:3.12-slim@digest instead: ATE's
# image cache cannot pull a kind-local tag from Docker Hub. Prefer
# scripts/lab04/apply-actor-report.sh (in-sandbox pinned MCP download).
# AX mounts AX_RUNNER_VOLUME_IMAGE at /opt/ax when the Task runs.

FROM quay.io/containers/kubernetes_mcp_server:v0.1.3@sha256:6347155616c49c78512114500688b50d275ddde7597b6a38cefe6f40a8c42c16 AS k8smcp

FROM docker.io/library/python:3.12-slim@sha256:4a68d3169325c47e1bafbb86425220f03fbdff6f079a419e8d39407183288217
RUN useradd --system --uid 65532 --create-home --home-dir /home/lab04 lab04 \
    && mkdir -p /etc/lab04 /opt/lab04 \
    && chown -R 65532:65532 /etc/lab04 /opt/lab04
COPY --from=k8smcp /app/kubernetes-mcp-server /usr/local/bin/kubernetes-mcp-server
COPY --chmod=0644 deploy/lab04/actor/k8s-mcp.toml /etc/lab04/k8s-mcp.toml
COPY --chmod=0755 scripts/lab04/actor_report.py /opt/lab04/actor_report.py
USER 65532:65532
ENV HOME=/home/lab04 \
    LAB04_K8S_MCP_BIN=/usr/local/bin/kubernetes-mcp-server \
    LAB04_K8S_MCP_CONFIG=/etc/lab04/k8s-mcp.toml \
    LAB04_REPORT_PATH=/workspace/cluster-report.json
ENTRYPOINT ["python3", "/opt/lab04/actor_report.py"]
