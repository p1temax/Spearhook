#!/usr/bin/env python3
"""
Local QR screen relay for Fishing Platform.

Continuously captures the screen (or a region), detects QR codes, and uploads
ONLY image frames to POST /api/qr-relay/frames/ using the relay upload token.
Also sends heartbeats so the console can show online/stale health.

Dependencies (macOS may need: brew install zbar):
  pip install -r requirements.txt

Windows: pyzbar is a ctypes wrapper, so the native DLLs must ship with the
wheel and be loadable:
  pip install --only-binary=:all: -r requirements.txt
libzbar-64.dll links against msvcr120.dll from the VC++ 2013 x64 runtime
(https://aka.ms/highdpimfc2013x64enu); the 2015-2022 redistributable does not
provide it.
"""

from __future__ import annotations

import argparse
import ctypes
import hashlib
import io
import math
import sys
import time
from pathlib import Path
from typing import Any, Iterator

import requests
import yaml

try:
    import mss
    from PIL import Image
    from pyzbar.pyzbar import decode as zbar_decode
except ImportError as exc:
    print(f"Missing dependency: {exc}", file=sys.stderr)
    print("Run: pip install -r requirements.txt", file=sys.stderr)
    print("On macOS also: brew install zbar", file=sys.stderr)
    print("On Windows use --only-binary=:all: (win_amd64 wheel ships the DLLs)", file=sys.stderr)
    print("and install the VC++ 2013 x64 runtime: https://aka.ms/highdpimfc2013x64enu", file=sys.stderr)
    sys.exit(1)

# mss 10 deprecates the mss.mss() factory; 9.x only ships the factory.
_MSS = getattr(mss, "MSS", None) or mss.mss


def load_config(path: Path) -> dict[str, Any]:
    data = yaml.safe_load(path.read_text(encoding="utf-8")) or {}
    if not isinstance(data, dict):
        raise ValueError("config must be a mapping")
    return data


def save_config(path: Path, data: dict[str, Any]) -> None:
    path.write_text(
        yaml.safe_dump(data, default_flow_style=False, allow_unicode=True, sort_keys=False),
        encoding="utf-8",
    )


def grab_frame(region: dict[str, int] | None) -> Image.Image:
    with _MSS() as sct:
        if region:
            monitor = {
                "left": int(region["left"]),
                "top": int(region["top"]),
                "width": int(region["width"]),
                "height": int(region["height"]),
            }
        else:
            monitor = sct.monitors[1]
        shot = sct.grab(monitor)
        return Image.frombytes("RGB", shot.size, shot.bgra, "raw", "BGRX")


def decode_qr_results(image: Image.Image) -> list[tuple[str, tuple[int, int, int, int]]]:
    results = zbar_decode(image)
    out: list[tuple[str, tuple[int, int, int, int]]] = []
    for item in results:
        try:
            text = item.data.decode("utf-8", errors="replace").strip()
        except Exception:
            continue
        if not text:
            continue
        rect = item.rect
        out.append((text, (int(rect.left), int(rect.top), int(rect.width), int(rect.height))))
    return out


def decode_payloads(image: Image.Image) -> list[str]:
    return [payload for payload, _ in decode_qr_results(image)]


# --- QR presence / expiry detection -----------------------------------------
#
# pyzbar returns [] for an expired QR: login pages grey the code out and stamp
# an "expired" overlay over it, which keeps it visually a QR but destroys
# decodability. Without extra signal, "no QR on screen" and "QR expired" look
# identical to the relay. We therefore look for QR finder patterns (the
# 1:1:3:1:1 dark/light run ratio of the three corner squares), which survives
# greying and overlays, and combine it with a staleness timer.

_FINDER_RATIO_TOLERANCE = 0.7   # single module runs
_FINDER_CENTER_TOLERANCE = 1.5  # the 3-module center run


def _otsu_threshold(gray: Image.Image) -> int:
    hist = gray.histogram()
    total = sum(hist)
    if total == 0:
        return 128
    sum_all = sum(i * c for i, c in enumerate(hist))
    sum_back = 0.0
    weight_back = 0
    best_var = -1.0
    best = 128
    for t in range(256):
        weight_back += hist[t]
        if weight_back == 0 or weight_back == total:
            continue
        weight_fore = total - weight_back
        sum_back += t * hist[t]
        mean_back = sum_back / weight_back
        mean_fore = (sum_all - sum_back) / weight_fore
        var = weight_back * weight_fore * (mean_back - mean_fore) ** 2
        if var > best_var:
            best_var = var
            best = t
    # +1 because callers test `pixel < threshold`; without it a pure black/white
    # image yields threshold 0 and no pixel ever counts as dark.
    return min(255, best + 1)


def _runs(values: bytes, threshold: int) -> list[tuple[int, int, bool]]:
    """Run-length encode a scanline into (start, length, is_dark) triples."""
    runs: list[tuple[int, int, bool]] = []
    if not values:
        return runs
    dark = values[0] < threshold
    start = 0
    for i in range(1, len(values)):
        cur = values[i] < threshold
        if cur != dark:
            runs.append((start, i - start, dark))
            start = i
            dark = cur
    runs.append((start, len(values) - start, dark))
    return runs


def _finder_centers(runs: list[tuple[int, int, bool]]) -> Iterator[tuple[float, float]]:
    """Yield (center_x, module_width) for 1:1:3:1:1 dark-light-dark-light-dark runs."""
    for i in range(len(runs) - 4):
        if not runs[i][2]:
            continue
        widths = [runs[i + k][1] for k in range(5)]
        module = sum(widths) / 7.0
        if module < 1.0:
            continue
        if any(abs(widths[k] / module - 1) > _FINDER_RATIO_TOLERANCE for k in (0, 1, 3, 4)):
            continue
        if abs(widths[2] / module - 3) > _FINDER_CENTER_TOLERANCE:
            continue
        center = runs[i][0] + widths[0] + widths[1] + widths[2] / 2.0
        yield center, module


def _finder_shape_ok(
    pixels: bytes, width: int, height: int, cx: float, cy: float, module: float, threshold: int
) -> bool:
    """Check the 7x7 finder template (dark ring + 3x3 core) plus its white margin.

    Text and barcode bars can produce the 1:1:3:1:1 ratio on a scanline, but
    they do not form this square structure, which is what actually tells a QR
    apart from other screen content.
    """
    origin_x = cx - 3.5 * module
    origin_y = cy - 3.5 * module
    matches = 0
    samples = 0
    for gy in range(7):
        for gx in range(7):
            x = int(origin_x + (gx + 0.5) * module)
            y = int(origin_y + (gy + 0.5) * module)
            if not (0 <= x < width and 0 <= y < height):
                continue
            samples += 1
            dark = pixels[y * width + x] < threshold
            expected_dark = gx in (0, 6) or gy in (0, 6) or (2 <= gx <= 4 and 2 <= gy <= 4)
            if dark == expected_dark:
                matches += 1
    if samples < 40 or matches / samples < 0.85:
        return False

    quiet = 0
    quiet_samples = 0
    for k in range(-1, 8):
        for gx, gy in ((k, -1), (k, 7), (-1, k), (7, k)):
            x = int(origin_x + (gx + 0.5) * module)
            y = int(origin_y + (gy + 0.5) * module)
            if not (0 <= x < width and 0 <= y < height):
                continue
            quiet_samples += 1
            if pixels[y * width + x] >= threshold:
                quiet += 1
    return quiet_samples > 0 and quiet / quiet_samples >= 0.7


def qr_structure_visible(image: Image.Image, max_side: int = 1024) -> bool:
    """True when at least two QR finder patterns are visible (decodable or not)."""
    gray = image.convert("L")
    if max(gray.size) > max_side:
        scale = max_side / float(max(gray.size))
        gray = gray.resize(
            (max(1, int(gray.width * scale)), max(1, int(gray.height * scale))),
            Image.BILINEAR,
        )
    width, height = gray.size
    threshold = _otsu_threshold(gray)
    pixels = gray.tobytes()

    hits: list[tuple[float, float, int]] = []
    for y in range(0, height, 4):
        row = pixels[y * width:(y + 1) * width]
        for center, module in _finder_centers(_runs(row, threshold)):
            hits.append((center, module, y))

    clusters: list[dict[str, Any]] = []
    for center, module, y in sorted(hits, key=lambda hit: (hit[0], hit[2])):
        for cluster in clusters:
            if (
                abs(center - cluster["x"]) <= 2.0 * cluster["module"]
                and abs(y - cluster["y"]) <= 4.0 * cluster["module"]
                and 0.6 <= module / cluster["module"] <= 1.7
            ):
                n = len(cluster["rows"])
                cluster["x"] = (cluster["x"] * n + center) / (n + 1)
                cluster["y"] = (cluster["y"] * n + y) / (n + 1)
                cluster["module"] = (cluster["module"] * n + module) / (n + 1)
                cluster["rows"].append(y)
                break
        else:
            clusters.append({"x": center, "y": float(y), "module": module, "rows": [y]})

    confirmed: list[tuple[float, float, float]] = []
    for cluster in clusters:
        rows = cluster["rows"]
        module = cluster["module"]
        span = max(rows) - min(rows)
        # Only the central 3-module band of a finder pattern yields the
        # 1:1:3:1:1 ratio, so hits span ~3 modules vertically. Anything much
        # taller is a band of text or barcode bars.
        if len(rows) < 2 or span < module or span > 5 * module:
            continue
        x = int(cluster["x"])
        if not 0 <= x < width:
            continue
        column = bytes(pixels[y * width + x] for y in range(height))
        if _finder_centers(_runs(column, threshold)) and _finder_shape_ok(
            pixels, width, height, cluster["x"], cluster["y"], module, threshold
        ):
            confirmed.append((cluster["x"], cluster["y"], module))

    # Two finders of the same QR sit at least 7 modules apart and share the
    # module size; image data can produce stray single matches, so require a
    # plausible pair rather than a majority vote.
    for i, (x1, y1, m1) in enumerate(confirmed):
        for x2, y2, m2 in confirmed[i + 1:]:
            if max(m1, m2) / min(m1, m2) > 1.35:
                continue
            if math.hypot(x1 - x2, y1 - y2) >= 7 * min(m1, m2):
                return True
    return False


def crop_qr(image: Image.Image, box: tuple[int, int, int, int], margin_ratio: float = 0.12) -> Image.Image:
    left, top, width, height = box
    if width <= 0 or height <= 0:
        return image
    margin = max(8, int(max(width, height) * margin_ratio))
    l = max(0, left - margin)
    t = max(0, top - margin)
    r = min(image.width, left + width + margin)
    b = min(image.height, top + height + margin)
    return image.crop((l, t, r, b))


def image_fingerprint(png_bytes: bytes, payload: str) -> str:
    h = hashlib.sha256()
    h.update(payload.encode("utf-8"))
    h.update(b"|")
    h.update(png_bytes)
    return h.hexdigest()


def to_png_bytes(image: Image.Image) -> bytes:
    buf = io.BytesIO()
    image.save(buf, format="PNG", optimize=True)
    return buf.getvalue()


def upload_frame(
    platform_url: str,
    token: str,
    png_bytes: bytes,
    payload: str,
    verify_tls: bool,
) -> None:
    url = platform_url.rstrip("/") + "/api/qr-relay/frames/"
    files = {"image": ("qr.png", png_bytes, "image/png")}
    data = {}
    if payload:
        data["payload"] = payload
    headers = {"X-QR-Relay-Token": token}
    resp = requests.post(
        url,
        headers=headers,
        files=files,
        data=data,
        timeout=30,
        verify=verify_tls,
    )
    if resp.status_code >= 400:
        raise RuntimeError(f"upload failed HTTP {resp.status_code}: {resp.text[:300]}")


def send_heartbeat(platform_url: str, token: str, verify_tls: bool, state: str = "") -> None:
    url = platform_url.rstrip("/") + "/api/qr-relay/heartbeat/"
    headers = {"X-QR-Relay-Token": token}
    data = {"state": state} if state else None
    resp = requests.post(url, headers=headers, data=data, timeout=15, verify=verify_tls)
    if resp.status_code >= 400:
        raise RuntimeError(f"heartbeat failed HTTP {resp.status_code}: {resp.text[:300]}")


def enable_dpi_awareness() -> None:
    """Windows: let Tk report physical pixels, matching mss capture coordinates.

    Without this, a DPI-unaware process gets virtualised coordinates (e.g. a
    3600x2260 screen at 200% shows as 1800x1130), so the saved region is half
    size and the relay crops the wrong area. mss sets the same awareness for
    its own process; the picker never instantiates mss, hence this helper.
    """
    if sys.platform != "win32":
        return
    try:
        ctypes.windll.shcore.SetProcessDpiAwareness(2)  # per-monitor
    except Exception:
        try:
            ctypes.windll.user32.SetProcessDPIAware()
        except Exception:
            pass


def pick_region_gui() -> dict[str, int]:
    """Fullscreen drag-to-select ROI using tkinter (stdlib)."""
    try:
        import tkinter as tk
    except ImportError as exc:
        raise RuntimeError("tkinter is required for --pick-region") from exc

    enable_dpi_awareness()
    root = tk.Tk()
    root.title("Select QR capture region")
    root.attributes("-fullscreen", True)
    root.attributes("-topmost", True)
    try:
        root.attributes("-alpha", 0.35)
    except tk.TclError:
        pass
    root.configure(bg="black")
    canvas = tk.Canvas(root, cursor="cross", bg="black", highlightthickness=0)
    canvas.pack(fill=tk.BOTH, expand=True)

    state: dict[str, Any] = {"x0": 0, "y0": 0, "rect": None, "done": None}

    def on_press(event: Any) -> None:
        state["x0"], state["y0"] = event.x, event.y
        if state["rect"] is not None:
            canvas.delete(state["rect"])
        state["rect"] = canvas.create_rectangle(
            event.x, event.y, event.x, event.y, outline="#22c55e", width=2
        )

    def on_drag(event: Any) -> None:
        if state["rect"] is None:
            return
        canvas.coords(state["rect"], state["x0"], state["y0"], event.x, event.y)

    def on_release(event: Any) -> None:
        x0, y0 = int(state["x0"]), int(state["y0"])
        x1, y1 = int(event.x), int(event.y)
        left, top = min(x0, x1), min(y0, y1)
        width, height = abs(x1 - x0), abs(y1 - y0)
        if width < 8 or height < 8:
            return
        state["done"] = {"left": left, "top": top, "width": width, "height": height}
        root.destroy()

    def on_escape(_: Any) -> None:
        state["done"] = None
        root.destroy()

    canvas.bind("<ButtonPress-1>", on_press)
    canvas.bind("<B1-Motion>", on_drag)
    canvas.bind("<ButtonRelease-1>", on_release)
    root.bind("<Escape>", on_escape)
    hint = tk.Label(
        root,
        text="Drag to select QR region · Esc to cancel",
        fg="white",
        bg="#111827",
        font=("Helvetica", 16),
    )
    hint.place(relx=0.5, y=24, anchor="n")
    root.mainloop()
    if not state["done"]:
        raise RuntimeError("region selection cancelled")
    return state["done"]


def main() -> int:
    parser = argparse.ArgumentParser(description="Fishing Platform QR screen relay")
    parser.add_argument(
        "-c",
        "--config",
        default=str(Path(__file__).with_name("config.yaml")),
        help="path to config.yaml",
    )
    parser.add_argument(
        "--pick-region",
        action="store_true",
        help="open a fullscreen ROI picker and write region into config.yaml",
    )
    args = parser.parse_args()
    cfg_path = Path(args.config)
    if not cfg_path.exists():
        example = Path(__file__).with_name("config.example.yaml")
        print(f"Config not found: {cfg_path}", file=sys.stderr)
        print(f"Copy {example} to config.yaml and edit tokens.", file=sys.stderr)
        return 1

    cfg = load_config(cfg_path)

    if args.pick_region:
        region = pick_region_gui()
        cfg["region"] = region
        save_config(cfg_path, cfg)
        print(f"[qr-relay] saved region to {cfg_path}: {region}")
        return 0

    platform_url = str(cfg.get("platform_url") or "").strip()
    token = str(cfg.get("upload_token") or "").strip()
    interval_ms = int(cfg.get("interval_ms") or 500)
    heartbeat_ms = int(cfg.get("heartbeat_interval_ms") or 3000)
    dedupe = bool(cfg.get("dedupe", True))
    verify_tls = bool(cfg.get("verify_tls", True))
    expired_after_ms = int(cfg.get("expired_after_ms") or 3000)
    region = cfg.get("region")
    if region is not None and not isinstance(region, dict):
        print("region must be a mapping or omitted", file=sys.stderr)
        return 1
    crop_to_qr = bool(cfg.get("crop_to_qr", True))

    if not platform_url or not token:
        print("platform_url and upload_token are required", file=sys.stderr)
        return 1

    print(
        f"[qr-relay] platform={platform_url} interval={interval_ms}ms "
        f"heartbeat={heartbeat_ms}ms"
    )
    last_fp = ""
    last_heartbeat = 0.0
    failures = 0
    qr_state = ""
    qr_visible_since = 0.0
    last_structure_check = 0.0
    structure_visible = False
    while True:
        try:
            now = time.time()
            frame = grab_frame(region if isinstance(region, dict) else None)
            payloads = decode_qr_results(frame)

            if payloads:
                if qr_state != "live":
                    qr_state = "live"
                    print("[qr-relay] qr state=live (decoded)")
                qr_visible_since = 0.0
            else:
                # Expired QRs stay on screen but stop decoding; look for finder
                # patterns at most once a second to keep the loop cheap.
                if now - last_structure_check >= 1.0:
                    structure_visible = qr_structure_visible(frame)
                    last_structure_check = now
                if structure_visible:
                    if qr_visible_since == 0.0:
                        qr_visible_since = now
                else:
                    qr_visible_since = 0.0
                if (
                    structure_visible
                    and qr_visible_since
                    and (now - qr_visible_since) * 1000 >= expired_after_ms
                ):
                    new_state = "expired"
                else:
                    new_state = "absent"
                if new_state != qr_state:
                    qr_state = new_state
                    if new_state == "expired":
                        print(
                            "[qr-relay] qr state=expired "
                            f"(QR visible but undecodable for {expired_after_ms // 1000}s)"
                        )
                    else:
                        print("[qr-relay] qr state=absent (no QR in frame)")

                if heartbeat_ms > 0 and (now - last_heartbeat) * 1000 >= heartbeat_ms:
                    send_heartbeat(platform_url, token, verify_tls, qr_state)
                    last_heartbeat = now
                    print(f"[qr-relay] heartbeat state={qr_state or 'unknown'}")
                time.sleep(max(interval_ms, 100) / 1000.0)
                continue
            payloads.sort(key=lambda item: item[1][2] * item[1][3], reverse=True)
            payload, box = payloads[0]
            if crop_to_qr:
                frame = crop_qr(frame, box)
            png_bytes = to_png_bytes(frame)
            fp = image_fingerprint(png_bytes, payload)
            if dedupe and fp == last_fp:
                if heartbeat_ms > 0 and (now - last_heartbeat) * 1000 >= heartbeat_ms:
                    send_heartbeat(platform_url, token, verify_tls, "live")
                    last_heartbeat = now
                time.sleep(max(interval_ms, 100) / 1000.0)
                continue
            upload_frame(platform_url, token, png_bytes, payload, verify_tls)
            last_fp = fp
            last_heartbeat = now
            failures = 0
            print(f"[qr-relay] uploaded ({len(png_bytes)} bytes) payload={payload[:80]}")
        except KeyboardInterrupt:
            print("\n[qr-relay] stopped")
            return 0
        except Exception as exc:  # noqa: BLE001 — keep loop alive
            failures += 1
            print(f"[qr-relay] error: {exc}", file=sys.stderr)
            time.sleep(min(5.0, 0.5 * failures))
            continue
        time.sleep(max(interval_ms, 100) / 1000.0)


if __name__ == "__main__":
    raise SystemExit(main())
