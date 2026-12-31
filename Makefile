.PHONY: test build dev notices release

GOTAGS ?= goolm
GOBUILD ?= -trimpath -ldflags "-s -w"
GOMEMLIMIT ?= 12GiB
CGO_ENABLED ?= 0
GOSCRATCH ?= $(or $(shell [ -w /var/tmp ] && printf '/var/tmp/ib-%s' "$$(id -u)"),$(or $(XDG_CACHE_HOME),$(HOME)/.cache)/icebath/gotmp)

define scratch
s="$(GOSCRATCH)"; mkdir -p -m 700 "$$s"; \
for d in "$$s"/*; do [ -d "$$d" ] && ! kill -0 "$${d##*/}" 2>/dev/null && rm -rf "$$d"; done; \
d="$$s/$$$$"; mkdir -p "$$d"; trap 'rm -rf "$$d"' EXIT; trap 'exit 130' INT TERM HUP;
endef

go = @echo 'GOMEMLIMIT=$(GOMEMLIMIT) CGO_ENABLED=$(CGO_ENABLED) go $(1)'; $(scratch) GOMEMLIMIT=$(GOMEMLIMIT) CGO_ENABLED=$(CGO_ENABLED) GOTMPDIR="$$d" TMPDIR="$$d" go $(1)

test:
	$(call go,test -tags "$(GOTAGS)" ./...)

build:
	$(call go,build $(GOBUILD) -tags "$(GOTAGS)" -o dist/icebath ./cmd/icebath)

dev:
	@echo 'GOMEMLIMIT=$(GOMEMLIMIT) CGO_ENABLED=$(CGO_ENABLED) go build -tags "$(GOTAGS)" ./cmd/icebath'; $(scratch) \
	GOMEMLIMIT=$(GOMEMLIMIT) CGO_ENABLED=$(CGO_ENABLED) GOTMPDIR="$$d" TMPDIR="$$d" go build -tags "$(GOTAGS)" -o "$$d/icebath" ./cmd/icebath && \
	{ trap - INT TERM HUP; GOMEMLIMIT=$(GOMEMLIMIT) "$$d/icebath"; }

notices:
	$(call go,run ./scripts/notices)

release:
	bash scripts/release/pushReleaseTag.sh $(RELEASE_FLAGS)
