# Binaries and static files are built by deploy/deploy.sh; this only packages them.
FROM gcr.io/distroless/static-debian12:nonroot AS base

FROM base AS control
COPY control /control
COPY policies /policies
COPY dashboard /www
ENTRYPOINT ["/control"]
CMD ["serve"]

FROM base AS pages
COPY pageserver /pageserver
COPY approver /www
ENTRYPOINT ["/pageserver"]

FROM base AS executor
COPY executor /executor
ENTRYPOINT ["/executor"]
CMD ["run"]
