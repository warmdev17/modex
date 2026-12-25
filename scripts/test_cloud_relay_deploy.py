"""Static contract validation for self-hosted Cloud Relay deployment templates."""
from __future__ import annotations

from pathlib import Path
import re
import unittest

REPO_ROOT = Path(__file__).resolve().parent.parent
DEPLOY_DIR = REPO_ROOT / "deploy" / "cloud-relay"
MAIN_GO = REPO_ROOT / "cmd" / "modex-cloud" / "main.go"
SERVER_GO = REPO_ROOT / "internal" / "cloud" / "server.go"
GO_MOD = REPO_ROOT / "go.mod"

REQUIRED_FILES = (
    "Dockerfile",
    "docker-compose.yml",
    "Caddyfile",
    ".env.example",
    "modex-cloud.service",
    "README.md",
)

SECRET_PATTERNS = (
    re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----"),
    re.compile(r"\bghp_[A-Za-z0-9]{20,}\b"),
    re.compile(r"\bgithub_pat_[A-Za-z0-9_]{20,}\b"),
    re.compile(r"\bAIza[0-9A-Za-z_-]{30,}\b"),
    re.compile(r"\bGOCSPX-[0-9A-Za-z_-]{20,}\b"),
    re.compile(r"\bxox[baprs]-[0-9A-Za-z-]{20,}\b"),
    re.compile(r"\bsk-[A-Za-z0-9]{20,}\b"),
    re.compile(r'"private_key"\s*:\s*"[^"]{16,}"'),
)


def parse_serve_flags(source: str) -> set[str]:
    """Extract CLI flags registered inside parseServeFlags in cmd/modex-cloud/main.go."""
    match = re.search(r"func parseServeFlags\([^)]*\)[^{]*\{(?P<body>.*?)^\}", source, re.S | re.M)
    if not match:
        raise AssertionError("parseServeFlags not found in cmd/modex-cloud/main.go")
    body = match.group("body")
    flags = set(re.findall(r'fs\.(?:String|Int|Bool|Duration)Var\(&[^,]+,\s*"([^"]+)"', body))
    flags.update(re.findall(r'fs\.(?:String|Int|Bool|Duration)\("([^"]+)"', body))
    if not flags:
        raise AssertionError("no flags extracted from parseServeFlags")
    return flags


def extract_compose_command_tokens(compose_text: str) -> list[str]:
    """Extract YAML list items under modex-cloud's command: key."""
    lines = compose_text.splitlines()
    tokens: list[str] = []
    in_modex = False
    in_cmd = False
    cmd_indent = 0
    for raw in lines:
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if re.match(r"^  modex-cloud:\s*$", raw):
            in_modex = True
            in_cmd = False
            continue
        if in_modex and indent <= 2 and not raw.startswith("    "):
            in_modex = False
            in_cmd = False
            continue
        if in_modex and re.match(r"^    command:\s*$", raw):
            in_cmd = True
            cmd_indent = indent
            continue
        if in_cmd:
            if indent <= cmd_indent:
                in_cmd = False
                continue
            item = re.match(r"^\s*-\s*(.+?)\s*$", raw)
            if item:
                tokens.append(item.group(1).strip().strip('"').strip("'"))
    if not tokens:
        raise AssertionError("no command tokens found for modex-cloud in docker-compose.yml")
    return tokens


def extract_systemd_exec_tokens(unit_text: str) -> list[str]:
    """Extract tokens from ExecStart in modex-cloud.service, joining backslash continuations."""
    joined = re.sub(r"\\\r?\n\s*", " ", unit_text)
    match = re.search(r"^ExecStart=(.+)$", joined, re.M)
    if not match:
        raise AssertionError("ExecStart not found in modex-cloud.service")
    return match.group(1).split()


def assert_flags_and_loopback(testcase: unittest.TestCase, tokens: list[str], registered: set[str], label: str) -> None:
    seen_flags: dict[str, str] = {}
    i = 0
    while i < len(tokens):
        tok = tokens[i]
        if tok.startswith("--"):
            if "=" in tok:
                name, val = tok[2:].split("=", 1)
                seen_flags[name] = val
            else:
                name = tok[2:]
                val = tokens[i + 1] if i + 1 < len(tokens) and not tokens[i + 1].startswith("--") else ""
                seen_flags[name] = val
            testcase.assertIn(name, registered, f"{label}: unregistered flag --{name}")
        i += 1

    testcase.assertIn("listen", seen_flags, f"{label}: must explicitly clear --listen= for loopback-only mode")
    testcase.assertEqual(seen_flags["listen"], "", f"{label}: --listen must be empty when only using --plain-listen")
    testcase.assertIn("plain-listen", seen_flags, f"{label}: missing --plain-listen")
    plain = seen_flags["plain-listen"]
    testcase.assertTrue(
        plain.startswith("127.0.0.1:") or plain.startswith("[::1]:"),
        f"{label}: --plain-listen must bind strictly to loopback, got {plain!r}",
    )


class CloudRelayDeployTemplatesTests(unittest.TestCase):
    def setUp(self) -> None:
        self.main_go = MAIN_GO.read_text(encoding="utf-8")
        self.server_go = SERVER_GO.read_text(encoding="utf-8")
        self.go_mod = GO_MOD.read_text(encoding="utf-8")
        self.registered_flags = parse_serve_flags(self.main_go)

    def test_required_files_exist_and_are_non_empty(self) -> None:
        for name in REQUIRED_FILES:
            path = DEPLOY_DIR / name
            self.assertTrue(path.is_file(), f"missing {path}")
            self.assertGreater(path.stat().st_size, 0, f"empty {path}")

    def test_compose_and_systemd_use_only_registered_flags_and_loopback(self) -> None:
        compose = (DEPLOY_DIR / "docker-compose.yml").read_text(encoding="utf-8")
        unit = (DEPLOY_DIR / "modex-cloud.service").read_text(encoding="utf-8")

        assert_flags_and_loopback(self, extract_compose_command_tokens(compose), self.registered_flags, "docker-compose.yml")
        assert_flags_and_loopback(self, extract_systemd_exec_tokens(unit), self.registered_flags, "modex-cloud.service")

    def test_compose_network_namespace_ports_volumes_and_real_healthcheck(self) -> None:
        compose = (DEPLOY_DIR / "docker-compose.yml").read_text(encoding="utf-8")
        self.assertRegex(compose, r'network_mode:\s*["\']service:caddy["\']')
        self.assertIn("- caddy", compose)
        self.assertIn('"80:80"', compose)
        self.assertIn('"443:443"', compose)
        self.assertIn("./Caddyfile:/etc/caddy/Caddyfile:ro", compose)
        for vol in ("caddy_data", "caddy_config", "modex_cloud_data"):
            self.assertIn(f"{vol}:", compose)
        self.assertIn('HandleFunc("/v1/ping"', self.server_go)
        self.assertIn("http://127.0.0.1:8443/v1/ping", compose)

    def test_caddyfile_proxies_loopback_with_unbuffered_streaming(self) -> None:
        caddy = (DEPLOY_DIR / "Caddyfile").read_text(encoding="utf-8")
        self.assertIn("{$MODEX_CLOUD_DOMAIN}", caddy)
        self.assertIn("reverse_proxy 127.0.0.1:8443", caddy)
        self.assertIn("flush_interval -1", caddy)
        self.assertIn("header_up -CF-Connecting-IP", caddy)
        self.assertIn("header_up -X-Real-IP", caddy)

    def test_dockerfile_matches_go_mod_minor_version_and_runs_non_root(self) -> None:
        go_match = re.search(r"^go\s+(\d+\.\d+)(?:\.\d+)?\s*$", self.go_mod, re.M)
        self.assertIsNotNone(go_match, "go version directive missing from go.mod")
        minor = go_match.group(1)

        dockerfile = (DEPLOY_DIR / "Dockerfile").read_text(encoding="utf-8")
        self.assertRegex(
            dockerfile,
            re.compile(rf"^FROM\s+golang:{re.escape(minor)}(?:\.\d+)?-alpine\s+AS\s+builder$", re.M),
        )
        self.assertIn("CGO_ENABLED=0", dockerfile)
        self.assertIn("./cmd/modex-cloud", dockerfile)
        self.assertIn('VOLUME ["/var/lib/modex-cloud"]', dockerfile)
        self.assertIn('ENTRYPOINT ["/usr/local/bin/modex-cloud"]', dockerfile)

        user_match = re.search(r"^USER\s+(\S+)\s*$", dockerfile, re.M)
        self.assertIsNotNone(user_match, "Dockerfile must specify a non-root USER")
        self.assertNotIn(user_match.group(1).split(":")[0], {"root", "0"})

    def test_systemd_unit_hardening_directives(self) -> None:
        unit = (DEPLOY_DIR / "modex-cloud.service").read_text(encoding="utf-8")
        required_lines = (
            "User=modex-cloud",
            "NoNewPrivileges=yes",
            "ProtectSystem=strict",
            "ProtectHome=yes",
            "PrivateTmp=yes",
            "ProtectKernelTunables=yes",
            "RestrictAddressFamilies=AF_INET AF_INET6",
            "ReadWritePaths=/var/lib/modex-cloud",
            "EnvironmentFile=/etc/modex-cloud/env",
            "ExecStartPre=/bin/sh -c 'test -n \"$$MODEX_CLOUD_DOMAIN\"'",
            "Restart=on-failure",
        )
        for line in required_lines:
            self.assertIn(line, unit)

    def test_templates_contain_no_real_secrets(self) -> None:
        for path in sorted(DEPLOY_DIR.iterdir()):
            if not path.is_file():
                continue
            text = path.read_text(encoding="utf-8")
            for pattern in SECRET_PATTERNS:
                self.assertIsNone(pattern.search(text), f"potential secret matched {pattern.pattern} in {path}")

    def test_readme_warns_about_shared_netns_force_recreate(self) -> None:
        readme = (DEPLOY_DIR / "README.md").read_text(encoding="utf-8")
        self.assertGreaterEqual(
            readme.count("docker compose up -d --force-recreate"),
            2,
            "README.md must document `docker compose up -d --force-recreate` in both EN and VI sections",
        )
        self.assertIn("strands `modex-cloud` on the old netns", readme)
        self.assertIn("kẹt ở netns cũ", readme)

    def test_docs_cross_link_deploy_templates(self) -> None:
        en_doc = REPO_ROOT / "docs" / "modex-cloud-relay.md"
        vi_doc = REPO_ROOT / "docs" / "vi" / "modex-cloud-relay.md"
        self.assertIn("../deploy/cloud-relay/README.md", en_doc.read_text(encoding="utf-8"))
        if vi_doc.is_file():
            self.assertIn("../../deploy/cloud-relay/README.md", vi_doc.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
