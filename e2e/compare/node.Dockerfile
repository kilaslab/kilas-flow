# KilasFlow with a Node.js beside it, for the kilasflow-node engine:
#   docker build -t kilasflow:local-node --build-arg KILASFLOW=kilasflow:local -f e2e/compare/node.Dockerfile e2e/compare
ARG KILASFLOW=kilasflow:local
FROM ${KILASFLOW} AS kilasflow

FROM gcr.io/distroless/nodejs24-debian12:nonroot
WORKDIR /app
COPY --from=kilasflow --chown=nonroot:nonroot /app /app
VOLUME ["/app/data"]
ENV KILASFLOW_CODE_JAVASCRIPT_NODE_PATH=/nodejs/bin/node
ENTRYPOINT ["/app/kilasflow"]
