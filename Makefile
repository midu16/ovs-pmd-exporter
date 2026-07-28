BINARY_NAME ?= ovs-pmd-exporter
IMAGE_REPO ?= quay.io/midu/ovs-pmd-exporter
IMAGE_TAG ?= latest
IMAGE ?= $(IMAGE_REPO):$(IMAGE_TAG)
CONTAINER_ENGINE ?= podman
OC ?= ../prega/bin/oc
KUBECONFIG ?= ../kubeconfig
NAMESPACE ?= openshift-ovs-pmd-exporter
BUILDDIR ?= bin

.PHONY: all build test image push deploy undeploy clean lint

all: build

build:
	$(CONTAINER_ENGINE) run --rm \
		-v $(CURDIR):/src:Z \
		-w /src \
		docker.io/golang:1.24-alpine \
		go build -ldflags='-s -w' -o $(BUILDDIR)/$(BINARY_NAME) ./cmd/ovs-pmd-exporter/

test:
	$(CONTAINER_ENGINE) run --rm \
		-v $(CURDIR):/src:Z \
		-w /src \
		docker.io/golang:1.24-alpine \
		go test -v ./...

image:
	$(CONTAINER_ENGINE) build -t $(IMAGE) .

push:
	$(CONTAINER_ENGINE) push $(IMAGE)

deploy:
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/namespace.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/rbac.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/daemonset.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/servicemonitor.yaml

undeploy:
	KUBECONFIG=$(KUBECONFIG) $(OC) delete -f deploy/servicemonitor.yaml --ignore-not-found
	KUBECONFIG=$(KUBECONFIG) $(OC) delete -f deploy/daemonset.yaml --ignore-not-found
	KUBECONFIG=$(KUBECONFIG) $(OC) delete -f deploy/rbac.yaml --ignore-not-found
	KUBECONFIG=$(KUBECONFIG) $(OC) delete -f deploy/namespace.yaml --ignore-not-found

clean:
	rm -rf $(BUILDDIR)

lint:
	$(CONTAINER_ENGINE) run --rm \
		-v $(CURDIR):/src:Z \
		-w /src \
		docker.io/golangci/golangci-lint:latest \
		golangci-lint run ./...
