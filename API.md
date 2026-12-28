# BrokkrMedia client API

Any HTTPS client can submit jobs. No application registration list, dashboard session or application-specific header value is required. Each saved key identifies one client. Use separate keys for different installations, even when they have the same display name.

## Client-directed conversions (v2)

Upgrade the worker first. Existing v1 jobs keep their original policy. Use POST /v2/job with the same TLS, bearer token, X-Transcode-Client, privileges, root mapping and streaming protocol described below. Keep using /v1/status and /v1/jobs/{JobID}. The endpoint determines the version. Do not send Version.

First inspect the source, using actual file size in bytes and modification time in Unix nanoseconds.

```json
{"Op":"scan","Root":"rushes","Path":"day1/clip.mkv","Size":12345678,"Modified":1760000000000000000}
```

On Inspected, read Media (Video, Audio, Tag, PixelFormat, AudioProfile, Channels, Width, Height, Duration in seconds, FrameRate, Transfer, Container, Tracks and Cover). The client decides whether to skip the file or send a conversion request. Keep the same source identity and snapshot the target for retries.

```json
{"Op":"convert","Root":"rushes","Path":"day1/clip.mkv","Size":12345678,"Modified":1760000000000000000,"Output":{"Container":"mp4","Video":{"Codec":"hevc","Tag":"hvc1","Quality":23},"Audio":{"Codec":"aac","Channels":2,"Bitrate":192000}}}
```

Use hevc/hvc1 or h264/avc1 with quality 16–32. For compatible video use copy with its matching target tag and omit Quality. For AAC-LC stereo encoding choose 96000–320000 bits/s. For compatible AAC-LC mono/stereo or silent media use {"Codec":"copy"} as Audio. Copy both streams for a remux. Resolution and frame rate are left unchanged. Detected HDR, 10/12-bit and extra tracks require manual review. The worker validates targets and chooses its own encoder. Arbitrary FFmpeg flags are unsupported. Ready delivery, shared storage options and digest verification follow v1 below.

## Provision a key

1. Open **Clients → Add client**. Choose a display name and privileges. The dashboard generates a random ID and a key immediately. Cancelling leaves the preview inactive.
2. Select an expiry date (end of day UTC). The default is one calendar year. Clear the date for a non-expiring key. Existing keys retain their expiry, including legacy keys without one.
3. All clients use the server data directory automatically. For a file at `incoming/tv/show.mp4`, send `"Root":"data","Path":"tv/show.mp4"` or `"Root":"tv","Path":"show.mp4"`. Direct non-hidden subdirectories of incoming are aliases. Configured mappings take precedence, except for the reserved `data` alias. Only place media intended for all scan and conversion clients in incoming. Sources must already be visible to the server.
4. Create client closes the drawer and attempts to copy the key. Check the notification. Reopen the client and select Show key to copy it again. The server authenticates with a digest and stores an encrypted copy of new and rotated secrets. Older digest-only keys require rotation to become viewable. Edits keep the key. Rotation invalidates the old key and keeps the expiry unless already expired, in which case it renews for a year. Revocation and expiry block subsequent requests. They do not cancel a stream already accepted.

| Privilege | Allowed operations |
| --- | --- |
| Status only | GET /v1/status without op, GET /v1/jobs/{JobID} for this client, POST /v1/job with Op=test |
| Scan only | Status operations, Op=scan and capacity checks for scan |
| Scan and transcode | All of the above plus Op=convert and capacity checks for convert |

## Authenticate and check capacity

Split the key on dots into `clientID.certificate.secret`. The middle field is the unpadded base64url encoding of the worker’s DER certificate. Use the first field verbatim in X-Transcode-Client and only the last field as the bearer token. Connect to the worker’s host and port using TLS 1.3 with the TLS server name `brokkrmedia`. Trust the certificate in the key. Do not follow redirects, log credentials or send them in URLs. A browser dashboard certificate can differ from the API certificate.

This standalone Go example reads a key from standard input and takes the HTTPS server URL as its only argument. Run `go run status.go https://media-host:8790 < client.key` with a private key file.

```go
package main

import (
    "crypto/tls"
    "crypto/x509"
    "encoding/base64"
    "fmt"
    "io"
    "log"
    "net/http"
    "net/url"
    "os"
    "strings"
    "time"
)

func main() {
    if len(os.Args) != 2 { log.Fatal("expected HTTPS server URL") }
    u, err := url.Parse(os.Args[1])
    if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
        (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
        log.Fatal("invalid server URL")
    }
    raw, err := io.ReadAll(io.LimitReader(os.Stdin, 16384))
    parts := strings.Split(strings.TrimSpace(string(raw)), ".")
    if err != nil || len(parts) != 3 { log.Fatal("invalid key") }
    der, err := base64.RawURLEncoding.DecodeString(parts[1])
    if err != nil { log.Fatal("invalid certificate encoding") }
    cert, err := x509.ParseCertificate(der)
    if err != nil { log.Fatal("invalid certificate") }
    roots := x509.NewCertPool()
    roots.AddCert(cert)
    client := http.Client{
        Timeout: 15 * time.Second,
        CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
        Transport: &http.Transport{TLSClientConfig: &tls.Config{
            RootCAs: roots, ServerName: "brokkrmedia", MinVersion: tls.VersionTLS13,
        }},
    }
    u.Path = "/v1/status"
    req, err := http.NewRequest("GET", u.String(), nil)
    if err != nil { log.Fatal(err) }
    req.Header.Set("X-Transcode-Client", parts[0])
    req.Header.Set("Authorization", "Bearer "+parts[2])
    resp, err := client.Do(req)
    if err != nil { log.Fatal(err) }
    defer resp.Body.Close()
    fmt.Println(resp.Status)
    io.Copy(os.Stdout, resp.Body)
}
```

## Submit a job

Use the ID and secret from the same key on every request. Replace the placeholders below.

```http
POST /v1/job HTTP/1.1
Host: media-host:8790
X-Transcode-Client: <clientID>
Authorization: Bearer <secret>
Content-Type: application/json

{"Op":"scan","Root":"rushes","Path":"day1/clip.mkv","Size":12345678,"Modified":1760000000000000000}
```

Send up to 8192 bytes. Use {"Op":"test"} alone to check connectivity and capabilities. For scan or convert, supply a relative path under a configured alias, exact byte size and integer Unix modification time in nanoseconds (checked to whole seconds). Both sides must see the same source. Supported extensions include MP4, M4V, MOV, WebM and MKV.

Handle HTTP 400 for malformed requests, 401 for invalid, expired or revoked credentials and 403 for insufficient privileges or disallowed inputs. For HTTP 200 read newline-delimited JSON one line at a time from the decoded HTTP body.

* Connected returns test diagnostics in Detail.
* Eligible means a scan recommends conversion. Skipped and Failed include a reason.
* Waiting means the slot or schedule is unavailable. Retry with backoff.
* A queued scan can wait up to 20 seconds for its turn before falling back to Waiting. Allow additional time for probing the video. Keep the request connected. Use X-Brokkr-Queue: skip for immediate admission decisions on new requests.
* Encoding provides progress in Percent. Continue reading.
* Ready is followed immediately after its newline by Size raw MP4 bytes. Read through the same buffered reader. Verify the SHA-256 hexadecimal Digest before publishing the temporary file. Discard partial files on errors or early EOF. Never overwrite a source that changed during conversion.

Closing the connection cancels work. Requests have a 12-hour limit. The worker defaults to one active job. Administrators can allow up to eight parallel jobs in Settings.

## Optional shared delivery

Resolve BaseDir as the selected share plus the worker UUID shown in General settings. With BaseDir, the client-specific directory is `finished/<clientID>`. Use the first field of the key, even if the display name changes. For a configured finished directory send Shared=true with convert. Ready then includes File, a relative MP4 basename, with Size and Digest and no binary body. Verify the copy before import, then remove it from that client's isolated folder. To test a mapping, create a file named .probe- followed by a random 26-character uppercase base32 token, containing exactly that token. Send Op=test, Shared=true and the token as Probe. Require Connected with File equal to the token and remove your probe. Cancelled is terminal. After an administrator clears waiting jobs, GET /v1/jobs/{id} reports Cancelled for the owning client. An attached scan receives Cancelled immediately. For disconnected clients the worker remembers one cancellation response for the next identical POST /v1/job for up to 24 hours, including across restarts. A later submission can start a new attempt. Only jobs already queued on this worker are affected. Retry Waiting within 90 seconds to retain the queue entry. The dashboard persists submitted waiting requests and history. Clients keep responsibility for retries and final import.

## Worker capacity

Send GET /v1/status with the same TLS and client headers as /v1/job. Use the optional query parameters op=scan or op=convert (default), root=alias to check a mapping, and shared=1 to require a configured finished directory.

```json
{"Parallel":3,"Running":1,"Waiting":0,"FreeSlots":2,"Busy":false,"Paused":false,"Benchmarking":false,"Allowed":true,"Reason":""}
```

FreeSlots reports immediately available slots for new work. It drops to zero during pauses, benchmarks, closed conversion hours, and queued work with priority. Scans ignore conversion hours. No job names or paths are returned.

Status is a snapshot. Send the optional X-Brokkr-Queue header with value skip on a new POST /v1/job to avoid adding a waiting entry if another client takes the slot first. A Waiting reply allows a later capacity check. Keep an accepted stream on its original worker. Never automatically resubmit an ambiguous transfer failure to another worker.

## Job status

Read the JobID from the conversion response or X-Brokkr-Job-ID header. GET /v1/jobs/{JobID} with the same bearer token and X-Transcode-Client returns the latest attempt with State, Percent, Detail, Size and a one-based Position when queued. Unknown jobs and jobs belonging to another client return 404. Keep the original stream open for delivery and retry waiting requests as before. Server completion describes delivery. The client verifies and imports the file separately.


### Worker discovery

Send authenticated `GET /v1/status?identity=1` with the same pinned certificate and headers as a job. In addition to capacity, the response includes `Hostname` (when available), `WorkerID` (canonical UUID for managed storage) and `Aliases` (available source folder names). Treat the hostname as a display label. Validate the UUID before joining paths. For shared output use `<local share>/<WorkerID>/finished/<clientID>` and verify with the shared probe before saving. Without a UUID use HTTPS delivery. Original videos must be available to the worker through matching aliases. Refresh discovery after changing source mappings.
