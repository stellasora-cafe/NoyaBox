"""Native frontend entry point for the upstream desktop engine."""
import inspect
import os
import sys
import threading
import time
from urllib.parse import urlsplit

from stellasora_toolkit import catalog_sync, official_banners
from stellasora_toolkit.desktop_engine import main


def install_native_policy():
    if os.environ.get("SS_CAFE_ENABLE_ICON_DOWNLOADS") == "1":
        return

    lock = threading.Lock()
    failures = 0
    blocked_until = 0.0

    def bounded_request(read, attempts):
        nonlocal failures, blocked_until
        for attempt in range(max(1, min(attempts, 2))):
            with lock:
                if time.monotonic() < blocked_until:
                    raise OSError("StellaBase temporarily unreachable")
            try:
                result = read()
            except OSError:
                with lock:
                    failures += 1
                    if failures >= 2:
                        blocked_until = time.monotonic() + 30
                        failures = 0
                        raise
                if attempt + 1 >= min(attempts, 2):
                    raise
                time.sleep(0.5)
            else:
                with lock:
                    failures = 0
                return result

    def install(module, name, replacement):
        original = getattr(module, name, None)
        try:
            actual = inspect.signature(original).parameters
            expected = inspect.signature(replacement).parameters
            if [(p.name, p.kind) for p in actual.values()] != [
                (p.name, p.kind) for p in expected.values()
            ]:
                raise ValueError("signature changed")
        except (TypeError, ValueError) as error:
            print(f"ss-cafe: skipping {module.__name__}.{name}: {error}", file=sys.stderr)
            return None
        setattr(module, name, replacement)
        return original

    def read_url(url, progress=None, timeout=5, attempts=2):
        if urlsplit(url).hostname != "stella.ennead.cc":
            return upstream_read(url, progress, timeout=timeout, attempts=attempts)

        def read():
            payload = upstream_read(url, progress, timeout=min(5, timeout), attempts=1)
            if not payload:
                raise OSError("Empty StellaBase response")
            return payload

        try:
            return bounded_request(read, attempts)
        except OSError:
            return b""

    def fetch_banners(timeout=5, lang=None):
        return bounded_request(lambda: upstream_fetch(timeout=min(5, timeout), lang=lang), 2)

    def refresh_banners(cache_path, attempts=2, *, lang=None):
        # fetch_banners owns retries, including when called directly by catalog_sync.
        return upstream_refresh(cache_path, attempts=1, lang=lang)

    def skip_icon(source_url, target, progress=None):
        return False

    def missing_icons():
        return []

    def sync_report(state_path=None, record_ids=None, progress=None):
        report = upstream_report(state_path, record_ids, progress)
        # The upstream report counts intentionally skipped portraits as failures.
        if "icon_failed" in report:
            report["icon_failed"] = []
        return report

    upstream_read = install(catalog_sync, "_read_url", read_url)
    upstream_fetch = install(official_banners, "fetch_banners", fetch_banners)
    if upstream_fetch:
        upstream_refresh = install(official_banners, "refresh_from_network", refresh_banners)
    install(catalog_sync, "missing_icon_targets", missing_icons)
    if install(catalog_sync, "_download_icon", skip_icon):
        upstream_report = install(catalog_sync, "sync_with_report", sync_report)


if __name__ == '__main__':
    install_native_policy()
    raise SystemExit(main())
