BINARY_NAME ?= ovs-pmd-exporter
IMAGE_REPO ?= quay.io/midu/ovs-pmd-exporter
IMAGE_TAG ?= latest
IMAGE ?= $(IMAGE_REPO):$(IMAGE_TAG)
CONTAINER_ENGINE ?= podman
OC ?= ../prega/bin/oc
KUBECONFIG ?= ../kubeconfig
NAMESPACE ?= openshift-ovs-pmd-exporter
BUILDDIR ?= bin
PLATFORMS ?= linux/amd64,linux/arm64,linux/ppc64le,linux/s390x

.PHONY: all build test test-cover image image-multiarch push push-multiarch deploy undeploy clean lint manifest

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

test-cover:
	$(CONTAINER_ENGINE) run --rm \
		-v $(CURDIR):/src:Z \
		-w /src \
		docker.io/golang:1.24-alpine \
		sh -c 'go test -v -coverprofile=coverage.out ./... && go tool cover -func=coverage.out'

image:
	$(CONTAINER_ENGINE) build -t $(IMAGE) .

image-multiarch: manifest
	@for platform in $(subst $(,), ,$(PLATFORMS)); do \
		echo "==> Building $$platform"; \
		$(CONTAINER_ENGINE) build --platform $$platform \
			--manifest $(IMAGE) .; \
	done

manifest:
	-$(CONTAINER_ENGINE) manifest rm $(IMAGE) 2>/dev/null
	$(CONTAINER_ENGINE) manifest create $(IMAGE)

push:
	$(CONTAINER_ENGINE) push $(IMAGE)

push-multiarch:
	$(CONTAINER_ENGINE) manifest push --all $(IMAGE) docker://$(IMAGE)

deploy:
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/namespace.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/rbac.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/daemonset.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f deploy/servicemonitor.yaml
	KUBECONFIG=$(KUBECONFIG) $(OC) apply -f manifests/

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

, := ,
