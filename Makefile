SHELL := /bin/bash
.DEFAULT_GOAL := help
.PHONY: help panel airplay2 prepare builders sources modules verify image offline verify-offline test
JOBS ?= 4
PANEL ?= stock
mount = --rm --network none -v "$(CURDIR):/src:ro"
rootfs = docker run $(mount) -e PANEL="$(PANEL)" -v "$(CURDIR)/out:/out"
source = -e SOURCE_MODULES=1 -v "$(CURDIR)/scratch:/scratch:ro"

help:
	@echo 'Read README.md first. No target flashes a device.'
	@echo 'make prepare   -> make modules -> make verify OR make image'
	@echo 'Optional WS v1: make panel, then use PANEL=v1 for verify and image'
	@echo 'Local recovery cache only: make verify-offline OR make offline'
	@echo 'Optional AirPlay 2: make airplay2, then use PANEL=ap2'

airplay2: panel
	bash ap2/build.sh

panel:
	bash scripts/panel.sh

builders:
	docker build -t capsula-local:rootfs .
	docker build -t capsula-local:kbuild -f Dockerfile.kernel .

sources:
	bash scripts/upstream.sh
	python3 scripts/fetch.py
	bash scripts/kernel-source.sh

prepare: builders sources
	python3 scripts/w1.py private/hciattach

modules:
	mkdir scratch
	docker run $(mount) -e JOBS="$(JOBS)" -v "$(CURDIR)/scratch:/scratch" capsula-local:kbuild

verify image offline verify-offline:
	@case "$(PANEL)" in stock) ;; v1|ap2) cd panel/integration && sha256sum -c panel.sha256 ;; *) echo 'Use PANEL=stock, PANEL=v1 or PANEL=ap2' >&2; exit 1 ;; esac
	@if [ "$(PANEL)" = ap2 ]; then cd ap2/out && sha256sum -c ../expected.sha256; fi
	mkdir -p -m700 private
	mkdir -m700 out
	$(rootfs) $(if $(filter image offline,$@),-v "$(CURDIR)/private:/board:ro") $(if $(filter verify image,$@),$(source)) $(if $(filter verify verify-offline,$@),-e VERIFY_ONLY=1) capsula-local:rootfs

test:
	python3 -m unittest discover -s tests -v
	for f in scripts/*.sh station/*.sh ap2/build.sh; do bash -n "$$f" || exit 1; done
