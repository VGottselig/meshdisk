# MeshDisk – Concept

Distributed, encrypted backup for small groups who know each other.
Basis: **Syncthing** (transport) + **restic** (backup) + a small **agent** (organisation).

As of: 2026-12-06 · Status: draft

---

## 1. Idea & goals

Several people (typically 2–6) provide storage to each other. Everyone backs up their data
to **r** other hosts (default r = 2).

- **Encryption is mandatory:** data on other hosts is always encrypted.
- **Self-organising:** no central server, no fixed leader.
- **Quota:** whoever gives storage gets storage – depending on the desired number of replicas.
- **Backup instead of sync:** protection against accidental deletion and ransomware, with
  trash logic. Sync is additionally offered only to your **own** devices (shares of
  backed-up folders).
- **No effort in everyday use:** a notice only when something is wrong.

### Trust model

The group knows each other; there is basic trust. The system protects against **mistakes
and technical failures**, not against malicious members. It follows that:

- no voting procedure, no hard quota enforcement
- entries in the group folder are signed, so nobody can act in another member's name
- encryption is still mandatory (stolen/discarded disks, privacy among each other)

### Non-goals

- open/anonymous groups, protection against malicious participants
- a replacement for a commercial cloud storage with an SLA

---

## 2. Architecture

One container per participant:

```
┌──────────────────────── Participant A ───────────────────────┐
│  source data ──► restic ──► local repository                 │
│                                     │ (sendonly)             │
│  agent ──REST──► syncthing ─────────┼──► host B (receiveencrypted)
│    │                                └──► host C (receiveencrypted)
│    └── reads/writes _mesh/ (sendreceive, all members)        │
└──────────────────────────────────────────────────────────────┘
```

| Component | Task |
|---|---|
| **syncthing** | transport, NAT traversal, encryption for untrusted devices |
| **restic** | snapshots, deduplication, retention, trash |
| **agent** (Go) | heartbeat, placement, aligning the Syncthing config, quota, status, notifications |

### Folders per participant

| Folder | Type locally | Type on other hosts | Content |
|---|---|---|---|
| `_mesh` | sendreceive | sendreceive (everyone) | group state (small, unencrypted) |
| `md-repo-…` | sendonly | receiveencrypted | the owner's backup repository |

The repository is already encrypted by restic; Syncthing's encryption is a second layer and
additionally hides file names and structure.

---

## 3. Self-organisation via `_mesh`

### Basic principle

> **Everyone only writes their own file – everyone computes with the same deterministic function.**

- No write conflicts (every file has exactly one writer).
- No leader needed: same input → same result on all nodes.
- Eventually consistent: if views differ briefly, they converge after the next sync.

### Structure

```
_mesh/
  group.json              # shared settings (rarely changed)
  nodes/
    <deviceID>.json       # written only by the respective node
  invites/<deviceID>.json # written by the inviting member
  removed/<deviceID>.json # devices removed for good
  versions/<holder>/…     # real-time: version lists of the holders
  requests/<owner>/…      # real-time: requests for versions
```

`group.json`:
```json
{
  "name": "family-friends",
  "replicas": 2,
  "heartbeat_interval_s": 900,
  "offline_warn_s": 86400,
  "offline_rebalance_s": 604800,
  "irregular_warn_s": 604800,
  "irregular_rebalance_s": 2592000
}
```

`nodes/<deviceID>.json` (shortened):
```json
{
  "id": "ABCD123-...",
  "name": "carla",
  "offered_gb": 1000,
  "donate_gb": 0,
  "heartbeat": "2026-12-01T10:15:00Z",
  "agent_version": "0.2.1",
  "availability": "always",
  "repos": { "md-repo-carla-…": { "copies": 2, "size_gb": 210, "replicas": { "…": { "pct": 100, "valid": true } } } },
  "holding": {
    "md-repo-anna-…":  { "bytes": 180000000000, "state": "idle" },
    "md-repo-bernd-…": { "bytes": 95000000000,  "state": "syncing" }
  },
  "leaving": false,
  "cert": "…", "sig": "…"
}
```

### Signs of life

| Heartbeat age | State | Consequence |
|---|---|---|
| < warn deadline | active | – |
| < rebalance deadline | offline | warning to the group, no redistribution |
| ≥ rebalance deadline | gone | replicas are moved to other hosts |

The deadlines depend on how the device runs (set in the wizard or the settings, stored as
`availability` in the node file):

| Availability | Examples | offline after | gone after |
|---|---|---|---|
| around the clock (`always`) | server, NAS, Raspberry Pi | 24 h | 7 days |
| occasionally (`irregular`) | gaming PC, office PC, laptop | 7 days | 30 days |

Nodes without a value count as `always` (shorter deadlines are the more careful assumption).

### Accounts with several devices

A member can run several devices, e.g. the PC (backs up, runs occasionally) and a NAS
(provides storage, runs 24/7). All devices of an account have the same recovery key; for the
second device you choose "Another device for my account" in the wizard and enter it.

- Node file: `account` (public account ID derived from the key), `account_proof` (HMAC over
  the own device ID, only verifiable with the key) and `account_devices` (devices whose proof
  this device has checked).
- Devices only belong to the same account if they list **each other** in `account_devices`.
  Whoever merely copies the account ID is not admitted.
- Quota: storage, donations and usage are added up over all devices of the account. A PC with
  0 GB uses the quota of its NAS.
- Placement: never on a device of the own account (it is in the same house), and if possible
  every copy at a different account. Only if that is not enough may one account hold two
  copies of the same folder. Devices with 0 GB are not a target.
- Folder IDs include the device name in their derivation, so the same folder on two devices of
  one account cannot be recognised as the same.

### Shares (sync with own devices)

A backed-up folder can additionally be shared with own devices: there it is kept as normal
files and synced in both directions (Syncthing `sendreceive`, **unencrypted**). Only what is
backed up can be shared – the backup still lies encrypted at other accounts.

- Settings: per source `share` (device IDs) and `share_id` (`md-share-<random>`, stays the same
  when unticking and ticking again); `shared_before` remembers deselected devices for the
  notice when reconnecting.
- Allowed devices: **proven devices of the own account** (`account_proof`) and devices with
  Syncthing only added by the user (`share_devices`). Checked when saving and again during
  reconciliation (`OwnDevices`): other accounts never get plain text.
- Devices with Syncthing only are added as Syncthing devices but never get `_mesh` or
  repositories. An ID that is a member of the group is rejected; if it later becomes one at
  another account, it no longer gets shares (notice). They do not count for detecting copied
  devices.
- Node file: `shares: {id: {devices: [device IDs of the own account], name: …}}` – opaque ID;
  the folder name is encrypted with a key derived from the recovery key, so only devices of the
  account can read it. Devices with Syncthing only are not listed.
- Another MeshDisk device of the account accepts a share (`received`) into a new or empty,
  writable folder under `/sources`; *Stop* only removes the share.
- Mounted read-only (`:ro`): `sendonly`, marker = the folder itself (`markerName "."`, because
  `.stfolder` cannot be created), notice in the web UI.
- Conflicts: on simultaneous changes Syncthing keeps both versions (`*.sync-conflict-*`). The
  agent looks for them as soon as the folder changes (Syncthing `sequence`), otherwise every
  10 minutes, and shows them.
- Deleting applies on all devices; a file comes back from the backup. `.stfolder` and
  `.stversions` are not backed up.
- Disconnecting (untick, device removed) only ends the share; the files stay.

### Optional "speaker"

For tasks exactly one device should take on (e.g. a collective notification): **the active node
with the smallest device ID**. Everyone computes this; if it fails, the next one takes over
automatically. No special rights.

---

## 4. Placement (rendezvous hashing)

For every repository folder `F` and every candidate host `H`:

```
score(F, H) = hash(F + "|" + H.id)
```

The `replicas` hosts with the highest score get the replica, with one exception: at least one
copy goes – if one has room – to the best-ranked device running around the clock. Otherwise all
copies of a folder might be on devices that are off at the same time. If there is a 24/7 device
but none with enough room, the agent warns. Candidates:

- active (or at least not "gone")
- not the owner itself (nor a device of its account)
- enough free offered storage

Properties:
- If a host disappears, **only its** replicas move.
- Every agent only implements its own part: share own folders with the targets, accept assigned folders.

### Moving a replica

1. The new host accepts the folder and syncs.
2. Only once the new host is complete does the old host release the replica.

So the number of replicas never drops below the target as long as enough hosts are available.

---

## 5. Enforced encryption

Enforced by the agent via the Syncthing REST API (`/rest/config`), on **both** sides:

- **Receiver:** folders from group members (except `_mesh`) are only accepted as
  `receiveencrypted`. Deviating configuration is corrected or the share is removed.
- **Sender:** a repository folder is only shared with other devices with an encryption
  password set.

This way no plain text data reaches other hosts even with a misconfigured client.

---

## 6. Quota & community storage

```
own quota  = offered_gb − donate_gb
condition  = Σ (size_gb × copies) ≤ own quota
```

Example: 1000 GB offered, 2 replicas → up to about 500 GB repository size.
What counts is the **actual repository size** (after deduplication/compression, including the trash).

- Exceeding it → **warning**, no hard block (trust model).
- **Donations (`donate_gb`)** go into a community pool used for **extra replicas** of all members
  (e.g. a third copy). Required replicas never lie solely on donated storage.
- Reducing a donation: notice period (e.g. 14 days) so redistribution happens in time.

---

## 7a. Real-time (default) and archive

Selectable per folder (`mode` in the settings: `realtime` | `archive`; older entries without a
value count as archive).

**Real-time**: the folder itself is the Syncthing folder (folder ID as for the archive, but
derived from `<slug>#realtime` – switching the mode yields a new folder). The holders get it as
"untrusted" (`receiveencrypted`, every file including its name encrypted individually) and keep
it with **staggered file versioning**, `maxAge` = the owner's trash period (`keep_days` in the
repository entry of the node file). No restic, no local repository. Shares with own devices run
in the same Syncthing folder (two folders on one path do not work): holders with a password,
own devices without.

Restoring individual versions:
1. The holder publishes `_mesh/versions/<holder>/<folder>.json`: encrypted names, timestamps,
   sizes from `.stversions` (rebuilt when the folder changes, otherwise every 10 min).
2. The owner decrypts the names (Syncthing: scrypt folder key, AES-SIV, base32hex) – entries not
   created with the owner's key drop out.
3. Request in `_mesh/requests/<owner>/<id>.json`; only the holder of the folder, and only for its
   owner, puts the encrypted files into its outbox (`<storage>/.outbox/<owner>/<id>/`), plus
   `status.json` (missing versions).
4. Outbox → inbox (`/restore/.inbox/<holder>/`) via a separate Syncthing folder (`md-out-…`,
   without a password – the content is already encrypted).
5. The owner decrypts with `syncthing decrypt` into `/restore/<folder>/<id>/<time>/` and deletes
   the request; the holder then empties its outbox.

Limits: restoring needs a reachable holder. After a total loss, "Download" fetches the current
state as files into `/restore/restored-…`; there is no "continue" as for the archive (select the
folder again). The space of the versions at the holder counts towards its used storage, but not
towards the owner's quota.

## 7. Backup, trash & deletion

Syncthing alone would distribute deletions and files encrypted by ransomware immediately.
That is why a **backup repository** is synced, not the source data.

### Trash model

| Action | Technology behind it |
|---|---|
| delete a file locally | missing from the next snapshot on → only in old snapshots = **trash** |
| period expires (default 30 days) | the retention rule removes old snapshots, maintenance frees storage |
| **empty trash** | remove deleted paths from all snapshots + prune → freed immediately |
| **restore** | from the last snapshot containing the file |

Rules:
- "Empty trash" only **deliberately and locally**, with confirmation and size. Never
  automatically because of missing files.
- The trash period is configurable per user; it uses quota.
- **Grace period on target hosts**: Syncthing versioning could keep deleted repository parts for
  a short while – protection in case the local repository including backups is destroyed or the
  trash emptied by mistake (open).

Display:
```
Trash: 214 GB · 1,832 files
  oldest entry: 27 days (released in 3 days)
  [Browse]  [Restore]  [Empty trash]
```

---

## 8. Recovery key

Everyone is responsible for their own key. **A password manager is a prerequisite.**

- One single recovery key per participant (160 random bits, as 8 groups of four `XXXX-XXXX-…`
  in Base32; lower case, spaces and 0/O, 1/I, 8/B are tolerated).
- Two passwords are derived from it via HMAC-SHA256: the restic repository password and the
  Syncthing folder password. The user only sees the key; the derived passwords are shown for
  experts under "Details".
- The agent creates the key on first start; the setup wizard shows it and only continues once
  saving it in the password manager has been confirmed.
- Reinstall after a loss: enter the existing key in the wizard (deliberately no environment
  variable – the key does not belong in Compose files). It can only be replaced as long as
  nothing has been encrypted with it.
- Locally it is stored for automatic operation in `/config/secrets.json` (mode 600).
- The master keys are stored encrypted in the repository itself; repository copy + recovery key
  are enough for a restore.
- The group holds no keys or parts of them (deliberate decision: no Shamir or similar).

### What holders and the group see

Holders and the group must not be able to tell *what* someone backs up.

- Folder IDs are derived from the recovery key (`md-repo-<name>-<HMAC>`), without folder names.
- The Syncthing label transferred to the holders is neutral ("MeshDisk backup").
- `_mesh` only contains ID, size, number of copies and replica state per folder; no names or paths.
- The holder's disk only contains files encrypted by Syncthing with encrypted names; inside is a
  restic repository (again encrypted packs).
- Inevitably visible: whom the copy belongs to, total size, number of (pack) files and when
  something changes.

---

## 9. Procedures

### Joining
1. The new member starts the container and gets its device ID.
2. An existing member invites it (invite code or device ID) → `_mesh` is shared.
3. The agent writes `nodes/<id>.json`, all agents recompute the placement.
4. Setup wizard: save the recovery key (confirm), set folders, copies, schedule, storage and
   bandwidth.
5. First backup, distribution to the assigned hosts.

### Leaving
1. Set `leaving: true`.
2. The replicas the node holds are redistributed (first complete at the new host, then released).
3. Then remove the device from the group.

### Recovery (total loss)
Procedure from the user's point of view (web UI *Restore → Backups of your other devices*):
1. Set up a new device and join the group (new device ID). In the wizard choose "Replace a lost
   device" and enter the recovery key. The "What to back up" step is skipped; the group step
   shows the backups found, and after finishing *Restore* opens directly.
2. The old device's backups appear with their size; **Download** fetches them from the holders.
   After the download the list shows the folder names again (from the restic snapshots).
3. **Browse / Restore** as for own backups (target `/restore`).
4. **Continue here …**: put the files back in place, choose the folder – the next backup goes
   into the same repository, unchanged data is not transferred again.
5. **Mark as lost**: the old device counts as *gone* right away; the copies it held for others
   are redistributed (without waiting for the 7 or 30 day deadlines). Its own backups stay with
   the holders.

Technology – how do the holders know they may trust the new device?
- Every device publishes `recovery_commit = sha256(token)` with
  `token = HMAC(recovery key, "meshdisk/recovery/<device-id>")`. The token itself stays secret.
- The replacement device knows the key, computes the old device's token and discloses it in
  `recovery_tokens`. Anyone can check it against the commit without knowing the key. A valid
  token also links the new device to the old one's account.
- Folders it wants back are listed in `recovering`. The holders then additionally share these
  folders with it (still `receiveencrypted` on their side).
- The replacement device creates the folder as **receiveonly with the folder password**:
  Syncthing decrypts on receipt, `syncthing decrypt` is not needed. Target `/data/repo/rc-…`.
  restic reads with `--no-lock` so nothing is changed in the downloaded repository.
- *Continue*: the folder becomes an own `sendonly` repository with the same folder ID and
  `adopted_from: <old device>`. The placement then counts the new device as the owner; the
  holders keep their copy, there is no redistribution.
- *Mark as lost*: `retired: [<old device>]`; only valid with a valid token.
- Observed (Syncthing 2.1): the receiveonly download can also get stuck with "pull: no such
  file". The healer restarts it like the replicas.

---

## 10. Agent – main loop

```
every N seconds:
  1. write own heartbeat + status to _mesh/nodes/<id>.json (signed)
  2. read all nodes/*.json + group.json (check signatures)
  3. compute the desired state (placement, quota, states)
  4. align the Syncthing config via REST (devices, shares, folder types, passwords)
  5. check/enforce the encryption rules
  6. heal stuck folders, real-time duties (version lists, requests)
```

Additionally: backup schedule (restic), maintenance/retention, the web UI.

---

## 11. Scope

- 2–6 participants, 0.5–2 TB each
- Setup: start the Compose file, join with an invite code
- Everyday use: no effort as long as no warning appears

---

## 12. Open points

- ~~Kopia or restic?~~ Decided: **restic** (lean, in the image via `apk`).
  Retention = trash period (`forget --keep-within <days>d --keep-last 1`, prune daily).
- Determine the trash size reliably (snapshot diff statistics)
- Syncthing's "untrusted devices" feature is still marked beta – watch its stability
- Automatic test restore (e.g. monthly)
- Stuck folders (observed in the testbed, Syncthing 2.1): the agent detects three cases and
  restarts the folder by pausing/resuming (see `internal/heal`): persistent pull errors at
  replicas, target "notSharing" at the owner, `_mesh` without updates despite a connection.
  Root cause in Syncthing still unclear.
- Isolation protection: if a node sees no other member as active, it removes no replicas.
- Weighting by capacity when hashing
- Notification channel

### Storage locations

Source data, own repository and replicas of others are separate paths (`/data/repo`,
`/data/hold`). So e.g. the own folder can be on the SSD and the storage provided for the group
on a large, slow HDD.

## 13. Next steps

1. ~~Test environment with several Syncthing containers~~ (testbed)
2. ~~Agent prototype~~ (first Python, Go since 0.2)
3. ~~Enforced encryption + moving replicas~~
4. ~~Backup integration (restic) + trash~~
5. Notifications, test restore, Windows/macOS packages
