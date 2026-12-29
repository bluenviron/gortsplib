LBITS := $(shell getconf LONG_BIT)
ifeq ($(LBITS),64)
RACE=-race
endif

test-examples:
	go build -o /dev/null ./examples/...

test-internal:
	go test -v $(RACE) -coverprofile=coverage-internal.txt ./internal/...

test-pkg:
	go test -v $(RACE) -coverprofile=coverage-pkg.txt ./pkg/...

test-root:
	go test -v $(RACE) -coverprofile=coverage-root.txt .

test: test-examples test-internal test-pkg test-root

define DOCKERFILE_TEST_32
ARG ARCH
FROM --platform=$$ARCH $(BASE_IMAGE)
RUN apk add --no-cache make git gcc musl-dev pkgconfig ffmpeg-dev
WORKDIR /s
COPY go.mod go.sum ./
RUN go mod download
COPY . ./
endef
export DOCKERFILE_TEST_32

test-32:
	echo "$$DOCKERFILE_TEST_32" | docker build -q . -f - -t temp --build-arg ARCH=i386
	docker run --rm \
	--name temp \
	temp \
	make test
