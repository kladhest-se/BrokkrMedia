# BrokkrMedia client API v1

Add a client under Roots in config.json, for example `"studio-1":{"rushes":"/srv/rushes"}`. IDs start with a lowercase ASCII letter and allow lowercase letters, digits, underscores and hyphens up to 63 characters. Only expose folders the client may read. Grant the service account read access. Run `sudo /usr/local/sbin/brokkrmediactl pair studio-1` after saving configuration. Repeating pair rotates access. Use revoke with the same ID to withdraw access. These commands restart the service.

Split the private pairing code on dots into client ID, unpadded base64url DER certificate and bearer secret. Trust only that certificate and verify the TLS name brokkrmedia using TLS 1.3. Never follow redirects. Store the code as a secret. The following illustrates a request after TLS negotiation.

```http
POST /v1/job HTTP/1.1
Host: media-host:8790
X-Transcode-Client: studio-1
Authorization: Bearer <secret>
Content-Type: application/json

{"Op":"scan","Root":"rushes","Path":"day1/clip.mkv","Size":12345678,"Modified":1760000000000000000}
```

Send up to 8192 bytes. Use {"Op":"test"} alone to check connectivity and capabilities. For scan or convert, supply a relative path under a configured alias, exact byte size and integer Unix modification time in nanoseconds (checked to whole seconds). Both sides must see the same source. Supported extensions include MP4, M4V, MOV, WebM and MKV.

Handle HTTP 400 for malformed requests, 401 for invalid credentials and 403 for disallowed inputs. For HTTP 200 read newline-delimited JSON one line at a time from the decoded HTTP body.

* Connected returns test diagnostics in Detail.
* Eligible means a scan recommends conversion. Skipped and Failed include a reason.
* Waiting means the slot or schedule is unavailable. Retry with backoff.
* Encoding provides progress in Percent. Continue reading.
* Ready is followed immediately after its newline by Size raw MP4 bytes. Read through the same buffered reader. Verify the SHA-256 hexadecimal Digest before publishing the temporary file. Discard partial files on errors or early EOF. Never overwrite a source that changed during conversion.

Closing the connection cancels work. Requests have a 12-hour limit. The worker defaults to one active job. Administrators can allow up to eight parallel jobs in Settings.

## Optional shared delivery

For a configured Finished directory send Shared=true with convert. Ready then includes File, a relative MP4 basename, with Size and Digest and no binary body. Verify the copy before import, then remove it from that client's isolated folder. To test a mapping, create a file named .probe- followed by a random 26-character uppercase base32 token, containing exactly that token. Send Op=test, Shared=true and the token as Probe. Require Connected with File equal to the token and remove your probe. Cancelled is terminal. Retry Waiting within 90 seconds to retain the queue entry. The dashboard persists submitted waiting requests and history. Clients keep responsibility for retries and final import.

## Worker capacity

Send GET /v1/status with the same TLS and client headers as /v1/job. Use the optional query parameters op=scan or op=convert (default), root=alias to check a mapping, and shared=1 to require a configured finished directory.

```json
{"Parallel":3,"Running":1,"Waiting":0,"FreeSlots":2,"Busy":false,"Paused":false,"Benchmarking":false,"Allowed":true,"Reason":""}
```

FreeSlots reports immediately available slots for new work. It drops to zero during pauses, benchmarks, closed conversion hours, and queued work with priority. Scans ignore conversion hours. No job names or paths are returned.

Status is a snapshot. Send the optional X-Brokkr-Queue header with value skip on a new POST /v1/job to avoid adding a waiting entry if another client takes the slot first. A Waiting reply allows a later capacity check. Keep an accepted stream on its original worker. Never automatically resubmit an ambiguous transfer failure to another worker.

## Job status

Read the JobID from the conversion response or X-Brokkr-Job-ID header. GET /v1/jobs/{JobID} with the same bearer token and X-Transcode-Client returns the latest attempt with State, Percent, Detail, Size and a one-based Position when queued. Unknown jobs and jobs belonging to another client return 404. Keep the original stream open for delivery and retry waiting requests as before. Server completion describes delivery. The client verifies and imports the file separately.
