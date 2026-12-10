# Aspera transfers (`asperatransferd`)

## Overview

The plug-in's Aspera commands (`aspera-upload` and `aspera-download`) use a local `asperatransferd` daemon, secured with TLS and an access token. The plug-in creates and starts it automatically on first use. You only need the steps below if you want to start and manage the daemon yourself.

A manually started daemon must use the files and locations below, otherwise the plug-in replaces it.

**Prerequisites:** `openssl` (on Windows it is included with Git for Windows, or you can install it separately), and the Aspera SDK in your SDK directory so that the `asperatransferd` binary exists.

| OS | SDK directory | Daemon binary |
| --- | --- | --- |
| Linux / macOS | `~/.aspera_sdk` | `~/.aspera_sdk/bin/asperatransferd` |
| Windows | `%USERPROFILE%\.aspera_sdk` | `%USERPROFILE%\.aspera_sdk\bin\asperatransferd.exe` |

## Start `asperatransferd` manually

On Windows, run all the PowerShell commands in the same terminal session, because they use the `$sdk` variable defined in step 1.

### 1. Create the directories

**Linux / macOS**

```bash
mkdir -p ~/.aspera_sdk/tls ~/.aspera_sdk/config ~/.aspera_sdk/bin
chmod 700 ~/.aspera_sdk ~/.aspera_sdk/tls ~/.aspera_sdk/config
```

**Windows (PowerShell)**

```powershell
$sdk = "$env:USERPROFILE\.aspera_sdk"
New-Item -ItemType Directory -Force "$sdk\tls", "$sdk\config", "$sdk\bin" | Out-Null
```

### 2. Generate the TLS key and certificate

**Linux / macOS**

```bash
openssl ecparam -name prime256v1 -genkey -noout -out ~/.aspera_sdk/tls/server.key
chmod 600 ~/.aspera_sdk/tls/server.key

openssl req -new -x509 -key ~/.aspera_sdk/tls/server.key \
  -out ~/.aspera_sdk/tls/server.crt \
  -days 90 \
  -subj "/CN=asperatransferd-local" \
  -addext "subjectAltName=IP:127.0.0.1" \
  -addext "basicConstraints=critical,CA:TRUE" \
  -addext "keyUsage=digitalSignature,keyCertSign" \
  -addext "extendedKeyUsage=serverAuth"
chmod 644 ~/.aspera_sdk/tls/server.crt
```

**Windows (PowerShell)**

```powershell
openssl ecparam -name prime256v1 -genkey -noout -out "$sdk\tls\server.key"

openssl req -new -x509 -key "$sdk\tls\server.key" `
  -out "$sdk\tls\server.crt" `
  -days 90 `
  -subj "/CN=asperatransferd-local" `
  -addext "subjectAltName=IP:127.0.0.1" `
  -addext "basicConstraints=critical,CA:TRUE" `
  -addext "keyUsage=digitalSignature,keyCertSign" `
  -addext "extendedKeyUsage=serverAuth"

# Make the private key readable only by you
icacls "$sdk\tls\server.key" /inheritance:r /grant:r "${env:USERNAME}:F"
```

### 3. Generate the access token

Keep this file name and location. The plug-in reads the token from it.

**Linux / macOS**

```bash
openssl rand -hex 32 > ~/.aspera_sdk/daemon.token
chmod 600 ~/.aspera_sdk/daemon.token
cat ~/.aspera_sdk/daemon.token
```

**Windows (PowerShell)**

The `-Encoding ascii` option is required: PowerShell's default encoding would corrupt the token file.

```powershell
openssl rand -hex 32 | Set-Content -Path "$sdk\daemon.token" -Encoding ascii -NoNewline
icacls "$sdk\daemon.token" /inheritance:r /grant:r "${env:USERNAME}:F"
Get-Content "$sdk\daemon.token"
```

### 4. Create the daemon config

Create `asperatransferd.json` in the `config` directory of your SDK directory (`~/.aspera_sdk/config/asperatransferd.json` on Linux / macOS, `%USERPROFILE%\.aspera_sdk\config\asperatransferd.json` on Windows), using the content below.

- Replace `<TOKEN>` with the value from step 3.
- Replace `<SDK_DIR>` with the absolute path of your SDK directory. Use forward slashes, even on Windows. For example: `/home/alice/.aspera_sdk` (Linux), `/Users/alice/.aspera_sdk` (macOS), or `C:/Users/alice/.aspera_sdk` (Windows).
- On Windows, save the file as UTF-8 without BOM.

```json
{
  "address": "127.0.0.1",
  "port": 55002,
  "authentication": { "enabled": true, "api_key": "<TOKEN>" },
  "tls": {
    "enabled": true,
    "certificate": "<SDK_DIR>/tls/server.crt",
    "key": "<SDK_DIR>/tls/server.key",
    "min_tls_version": "TLSv13"
  }
}
```

Restrict access to the file:

**Linux / macOS**

```bash
chmod 600 ~/.aspera_sdk/config/asperatransferd.json
```

**Windows (PowerShell)**

```powershell
icacls "$sdk\config\asperatransferd.json" /inheritance:r /grant:r "${env:USERNAME}:F"
```

### 5. Start the daemon

**Linux / macOS**

```bash
# foreground
~/.aspera_sdk/bin/asperatransferd --config ~/.aspera_sdk/config/asperatransferd.json

# or background
nohup ~/.aspera_sdk/bin/asperatransferd --config ~/.aspera_sdk/config/asperatransferd.json \
  > ~/.aspera_sdk/asperatransferd.log 2>&1 &
```

**Windows (PowerShell)**

```powershell
# foreground
& "$sdk\bin\asperatransferd.exe" --config "$sdk\config\asperatransferd.json"

# or background
Start-Process -FilePath "$sdk\bin\asperatransferd.exe" `
  -ArgumentList "--config", "$sdk\config\asperatransferd.json" `
  -WindowStyle Hidden `
  -RedirectStandardOutput "$sdk\asperatransferd.log" `
  -RedirectStandardError "$sdk\asperatransferd.err.log"
```

### 6. Run a transfer

**Linux / macOS**

```bash
export IBMCLOUD_API_KEY=<your API key>
ibmcloud cos aspera-upload --bucket my-cos-bucket --key test.txt ./test.txt
```

**Windows (PowerShell)**

```powershell
$env:IBMCLOUD_API_KEY = "<your API key>"
ibmcloud cos aspera-upload --bucket my-cos-bucket --key test.txt .\test.txt
```

The plug-in detects the running daemon and uses it without restarting it.

## Troubleshooting

- **The plug-in keeps replacing my daemon.** Check that `daemon.token` contains the same token as `api_key` in the config, and that the certificate is valid for `127.0.0.1`.
- **`port 55002 is already in use by another user or service`.** Free the port, or set a different `port` in `asperatransferd.json`.
- **TLS errors after about 90 days.** The certificate has expired. Repeat step 2 and restart the daemon.
