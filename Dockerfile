FROM gcr.io/distroless/static-debian12:nonroot

COPY vantaged /vantaged

USER nonroot
EXPOSE 7687
VOLUME ["/data"]
# Distroless has no shell or HTTP client, so the probe runs inside the binary.
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/vantaged", "--healthcheck", "--listen", ":7687"]
ENTRYPOINT ["/vantaged"]
CMD ["--data-dir", "/data", "--listen", ":7687"]
