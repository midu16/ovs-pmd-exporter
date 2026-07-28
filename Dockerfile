FROM docker.io/golang:1.24-alpine AS builder

RUN apk add --no-cache git make

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags='-s -w' -o /ovs-pmd-exporter ./cmd/ovs-pmd-exporter/

FROM registry.access.redhat.com/ubi9-minimal:latest

LABEL io.k8s.display-name="OVS PMD Exporter" \
      io.k8s.description="Prometheus exporter for OVS DPDK PMD thread RX queue assignments" \
      io.openshift.tags="ovs,dpdk,pmd,prometheus,exporter" \
      maintainer="Red Hat"

COPY --from=builder /ovs-pmd-exporter /usr/bin/ovs-pmd-exporter

EXPOSE 9809

ENTRYPOINT ["ovs-pmd-exporter"]
