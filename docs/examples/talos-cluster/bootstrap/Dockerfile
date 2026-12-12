FROM ghcr.io/siderolabs/talosctl:v1.14.1 AS talosctl
FROM registry.k8s.io/kubectl:v1.34.0 AS kubectl

FROM alpine:3.22
COPY --from=talosctl /talosctl /usr/local/bin/talosctl
COPY --from=kubectl /bin/kubectl /usr/local/bin/kubectl
COPY bootstrap.sh /usr/local/bin/bootstrap.sh
RUN adduser -D -u 10001 bootstrap
USER 10001
ENTRYPOINT ["/usr/local/bin/bootstrap.sh"]
