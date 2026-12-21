# The image holds only the static `massive` binary and CA certificates.
# GoReleaser copies in the binary that it built for the target platform.
# The container has no keychain, so it reads the key from MASSIVE_API_KEY.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY $TARGETPLATFORM/massive /usr/local/bin/massive
ENV MASSIVE_NO_KEYCHAIN=1
ENTRYPOINT ["/usr/local/bin/massive"]
