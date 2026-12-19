.DEFAULT_GOAL := apk
ANDROID_DIR ?= android
ADB ?= adb
GRADLE ?= ./gradlew
APK := $(ANDROID_DIR)/app/build/outputs/apk/debug/app-debug.apk
PACKAGE := dev.modex
# Gradle does not run with the system JDK 25; override MODEX_JAVA_HOME when needed.
MODEX_JAVA_HOME ?= $(shell if test -x /home/linuxbrew/.linuxbrew/opt/openjdk@21/bin/java; then printf '%s' /home/linuxbrew/.linuxbrew/opt/openjdk@21; else printf '%s' "$$JAVA_HOME"; fi)
MODEX_GRADLE_USER_HOME := $(if $(GRADLE_USER_HOME),$(GRADLE_USER_HOME),$(if $(XDG_CACHE_HOME),$(XDG_CACHE_HOME),$(HOME)/.cache)/modex-gradle)
HOST_BINARY ?= $(PREFIX)/bin/modex-host
WORKSPACE ?= $(CURDIR)
STATE_DIR ?= $(HOME)/.local/state/modex-phone
CODEX ?= codex
PREFIX ?= $(HOME)/.local
EMULATOR ?= emulator
AVD ?= Pixel_4_XL
EMULATOR_SERIAL ?= emulator-5554
EMULATOR_PROFILE ?= .modex/emulator.json

.PHONY: emulator emulator-apk emulator-install emulator-start emulator-stop emulator-host

emulator-host:
	$(MAKE) host

emulator-apk:
	cd $(ANDROID_DIR) && JAVA_HOME=$(MODEX_JAVA_HOME) GRADLE_USER_HOME="$(MODEX_GRADLE_USER_HOME)" $(GRADLE) assembleDebug assembleDebugAndroidTest

emulator: emulator-apk
	$(MAKE) emulator-install

emulator-install:
	python3 scripts/install_emulator.py --adb "$(ADB)" --serial "$(EMULATOR_SERIAL)" --profile "$(EMULATOR_PROFILE)"

emulator-start:
	@mkdir -p .modex
	@nohup "$(EMULATOR)" -avd "$(AVD)" -port "$(patsubst emulator-%,%,$(EMULATOR_SERIAL))" -no-snapshot > .modex/emulator.log 2>&1 &
	@echo "Pixel starting. Run make emulator to install and open Modex."

emulator-stop:
	$(ADB) -s "$(EMULATOR_SERIAL)" emu kill

.PHONY: apk install-apk install-android launch-android

apk:
	cd $(ANDROID_DIR) && JAVA_HOME=$(MODEX_JAVA_HOME) GRADLE_USER_HOME="$(MODEX_GRADLE_USER_HOME)" $(GRADLE) assembleDebug

install-apk:
	$(ADB) install -r $(APK)

install-android: apk install-apk

launch-android: install-android
	$(ADB) shell monkey -p $(PACKAGE) 1

.PHONY: build host-build host host-attach host-stop

build host-build:
	PREFIX="$(PREFIX)" HOST_BINARY="$(HOST_BINARY)" ./scripts/build.sh

host: host-build
	"$(HOST_BINARY)" --background --workspace "$(WORKSPACE)" --state-dir "$(STATE_DIR)" --codex "$(CODEX)"

host-attach:
	"$(HOST_BINARY)" --attach --state-dir "$(STATE_DIR)"

host-stop:
	"$(HOST_BINARY)" --stop --state-dir "$(STATE_DIR)"

.PHONY: cli install-cli

# Choose by title or create new; THREAD remains an optional shortcut.
cli: host-build
	"$(HOST_BINARY)" --cli --thread "$(THREAD)" --workspace "$(WORKSPACE)" --codex "$(CODEX)" --state-dir "$(STATE_DIR)"

install-cli:
	PREFIX="$(PREFIX)" HOST_BINARY="$(HOST_BINARY)" ./scripts/build.sh
