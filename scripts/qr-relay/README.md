# QR Screen Relay

Local helper for **authorized** QR login/session relay exercises.

中文说明见 [README.zh.md](README.zh.md)。

Preferred: download `fishing-qr-relay.zip` from **Workbench → QR Phishing** in the platform UI (includes `config.yaml` template).

1. Create a relay in **Workbench → QR Phishing** and copy the **upload token** (shown once).
2. Put the token into `config.yaml` (`upload_token`).
3. Install deps and run:

```bash
# macOS QR decoder native lib
brew install zbar

python3 -m venv .venv
source .venv/bin/activate
pip install -r requirements.txt

# Optional: pick a screen region (ROI) with a drag overlay
python qr_relay.py --pick-region -c config.yaml

python qr_relay.py -c config.yaml
```

### Windows

`pyzbar` is a thin `ctypes` wrapper, so the native library and its C runtime must both be present:

- Install the Windows wheel — it ships `libzbar-64.dll` + `libiconv.dll`:
  `pip install --only-binary=:all: -r requirements.txt`
- `libzbar-64.dll` links against **MSVCR120.dll** from the **VC++ 2013 x64** runtime
  (https://aka.ms/highdpimfc2013x64enu). The 2015–2022 redistributable does **not** provide it.
- Skip `brew install zbar`; activate the venv with `.venv\Scripts\activate`.

`--pick-region` saves **physical pixels** (the picker enables DPI awareness itself), so re-pick after changing display scaling.

The script:

- Uploads the **QR area** to `POST /api/qr-relay/frames/` (auto-cropped; set `crop_to_qr: false` to upload the full frame)
- Sends `POST /api/qr-relay/heartbeat/` when no new QR is uploaded (keeps console health online)
- Reports `state=live|expired|absent` with every heartbeat: `expired` means QR finder patterns are still on screen but the code has not decoded for `expired_after_ms` (default 3000), which is what login pages show when a code times out
- Re-decodes QR text on every capture and includes it as multipart field `payload`

Header: `X-QR-Relay-Token: <token>`  
Multipart field: `image` (png/jpeg/gif/webp, ≤ 2 MiB)

Public hosted URL (always latest frame):

`GET /q/{slug}.png`
