# MeshDisk – Concept

Distributed, encrypted backup for small groups who know each other.
Basis: **Syncthing** (transport, encryption, versions) + a small **agent** (organisation).

As of: 2026-12-07 · Status: draft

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
│  source folder (sendonly) ──► syncthing ──┬──► host B (receiveencrypted)
│                                 ▲         └──► host C (receiveencrypted)
│  agent ──────────── REST ───────┘                            │
│    │                                                         │
│    └── reads/writes _mesh/ (sendreceive, all members)        │
└──────────────────────────────────────────────────────────────┘
```

| Component | Task |
|---|---|
| **syncthing** | transport, NAT traversal, encryption for untrusted devices |
| **syncthing versioning** (at the holders) | trash: deleted and overwritten versions |
| **agent** (Go) | heartbeat, placement, aligning the Syncthing config, quota, status, notifications |

### Folders per participant

| Folder | Type locally | Type on other hosts | Content |
|---|---|---|---|
| `_mesh` | sendreceive | sendreceive (everyone) | group state (small, unencrypted) |
| `md-repo-…` | sendonly | receiveencrypted | a backed-up folder of the owner |

The holders only get files encrypted individually by Syncthing, including their names.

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
| always on (`always`) | server, NAS, Raspberry Pi | 24 h | 7 days |
| sometimes off (`irregular`) | gaming PC, office PC, laptop | 7 days | 30 days |

Nodes without a value count as `always` (shorter deadlines are the more careful assumption).

### Accounts with several devices

A member can run several devices, e.g. the PC (backs up, sometimes off) and a NAS
(provides storage, always on). All devices of an account have the same recovery key; for the
second device you choose "Another device for my account" in the wizard and enter it.

- **Account key:** an Ed25519 key pair derived from the recovery key with HKDF-SHA256
  (label `meshdisk/account-signing`) – the same on every device of the account and after a
  reinstall; nothing to keep besides the recovery key. The account ID is a hash of the public
  key (`acc-…`), so nobody can publish another key under an existing account ID.
- Node file: `account` (account ID), `account_key` (`mdkey1:…`, the public key) and
  `account_sig` – the account's signature over the own device ID. **Any member** can check that
  a device belongs to an account, without the recovery key; copying the fields of another
  device does not help (the signature is bound to the device ID). Devices belong to the same
  account if both carry a valid signature of it.
- Admission of a device of an account in the group (another device, a replacement after a
  loss, a copied config folder): it shows its account key and signature in its Syncthing device
  name (`[meshdisk-account:<key>.<signature>]`, the only thing an unknown device can show) and
  **every member** that sees it checks it and invites it (`AcceptPendingDevices`). No invite
  code; a device removed for good stays out.
- Finding the group: in the local network every member announces itself every 30 s by UDP
  broadcast on port 22027 (`meshdisk: 2`, `account`, `device`, `name`, `sig` = account
  signature of that device). A device that took over a key and is in no group yet
  (`key_adopted`) listens, checks the signature and joins through that device (`account_join`,
  bootstrap). A copied announcement only points at the real device. Elsewhere the **emergency
  card** names devices of the group (see Recovery); without it an invite code is needed.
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

- **Devices of the own account choose themselves:** every backed-up folder is offered to all
  proven devices of the account (node file `shares`). Accepting one (`received`) lists it among
  that device's own `shares`; the backing-up device sees that subscription and shares the folder
  with it. Nothing to set on the backing-up device; *Stop* on the other one ends it again.
- Settings: per source `share` (device IDs – devices with Syncthing only; devices of the account
  ticked by older versions stay) and `share_id` (`md-share-<random>`, stays the same when
  unticking and ticking again); `shared_before` remembers deselected devices for the notice when
  reconnecting.
- Allowed devices: **proven devices of the own account** (`account_sig`) and devices with
  Syncthing only added by the user (`share_devices`). Checked when saving and again during
  reconciliation (`OwnDevices`): other accounts never get plain text.
- Devices with Syncthing only are added as Syncthing devices but never get `_mesh` or
  repositories. An ID that is a member of the group is rejected; if it later becomes one at
  another account, it no longer gets shares (notice). They do not count for detecting copied
  devices.
- Node file: `shares: {id: {devices: [device IDs of the own account], name: …}}` – opaque ID
  (an accepted share appears with its ID and no devices = subscription);
  the folder name is encrypted with a key derived from the recovery key, so only devices of the
  account can read it. Devices with Syncthing only are not listed.
- Another MeshDisk device of the account accepts a share (`received`) into a new or empty,
  writable folder under `/sources`; *Stop* only removes the share.
- Mounted read-only (`:ro`): `sendonly`, marker = one of the folder's own entries, because
  `.stfolder` cannot be created; notice in the web UI.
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
copy goes – if one has room – to the best-ranked always-on device. Otherwise all
copies of a folder might be on devices that are off at the same time. If there is an always-on device
but none with enough room, the agent warns. Candidates:

- active (or at least not "gone")
- not the owner itself (nor a device of its account)
- enough free offered storage

Properties:
- If a host disappears, **only its** replicas move.
- Every agent only implements its own part: share own folders with the targets, accept assigned folders.

### Moving a replica

1. The new host accepts the folder and syncs.
2. Only once the new host is complete does the old host release the replica – after a waiting
   time of one hour in which nothing may have changed about that (at most the group's rebalance
   deadline). The same wait applies when a repository is no longer in the group.
3. The old host deletes the current files but keeps the **old versions** (`.stversions`) until the
   owner's trash period is over: noted in `agent-state.json` (`kept`), published as `kept` (bytes)
   in the node file, still listed in `_mesh/versions` and handed out through the outbox. The new
   host starts without old versions. If the copy comes back earlier, it goes to the same place.
   Not kept if the owner has left the group or one of the two excludes the other.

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

## 7. Backup, versions & trash

The folder itself is the Syncthing folder (folder ID derived from `<slug>#realtime` – the
suffix stems from the former archive mode and keeps existing IDs). The holders get it as
"untrusted" (`receiveencrypted`, every file including its name encrypted individually) and keep
it with **staggered file versioning**, `maxAge` = the owner's trash period (`keep_days`, `mode:
realtime` in the repository entry of the node file). Shares with own devices run in the same
Syncthing folder (two folders on one path do not work): holders with a password, own devices
without.

Syncthing alone would distribute deletions and files encrypted by ransomware immediately – the
versions at the holders are the protection against that, as long as the trash period lasts.

Restoring individual versions:
1. The holder publishes `_mesh/versions/<holder>/<folder>.json`: encrypted names, timestamps,
   sizes from `.stversions` (rebuilt when the folder changes, otherwise every 10 min).
2. The owner decrypts the names (Syncthing: scrypt folder key, AES-SIV, base32hex) – entries not
   created with the owner's key drop out.
3. Request in `_mesh/requests/<owner>/<id>.json`; only the holder of the folder, and only for its
   owner, puts the encrypted files into its outbox (`<storage>/.outbox/<owner>/<id>/`), plus
   `status.json` (missing versions).
4. Outbox → inbox (`/config/inbox/<holder>/`) via a separate Syncthing folder (`md-out-…`,
   without a password – the content is already encrypted).
5. The owner decrypts with `syncthing decrypt` into a new folder `restored-<date>-<time>` in the
   target the user chose when requesting (a writable folder under `/sources`, suggested: where
   the file comes from) and deletes the request; the holder then empties its outbox. Nothing
   existing is ever overwritten.

Members leave only with a signed removal entry; if a node file is missing or unreadable, the last
good state stays valid.

**Own folder not available** (disk not connected): Syncthing stops the folder because its marker is
missing, so nothing is passed on as deleted; the device warns and publishes `unavailable` in the
repository entry. An empty or missing folder is never given the marker `.`, which would be present on
an empty mount point, too. Configurations of older versions with that marker are corrected before
every start of Syncthing, which scans right away.

**Unreadable files** (no permission) are missing in the index, so the copies count as complete without
them: the device warns with their number and an example. A `.stignore` in the folder is shown as an
exception.

**Clock ahead:** the heartbeat of such a device lies in the future, and it would count as online long
after it is gone. Instead of the heartbeat, the time counts at which this device saw it first.

**Disk with copies not available** at a holder: the holder publishes `missing_since` for these copies.
The owner counts them as 0 %, both sides warn. After the rebalance deadline of the holder it is no
target for them any more and gets no further copies; it keeps the folders in Syncthing, so
everything returns to normal if the disk comes back (the folder is restarted then: started without the
disk, Syncthing does not know the encryption token of the copy and would not share it). Removing the storage location or setting it to
0 GB gives the copies up. Nothing is created in a storage location in this state.

**Damaged copies:** files of a held copy that vanish or change on the holder's disk are local changes
for Syncthing – it neither fetches them again nor tells the owner. The holder publishes their number
(`damaged`), so the owner no longer counts the copy as complete. Once the damage has lasted 90 s and
the owner is connected and has the folder available, the holder puts empty placeholders where files
are missing and reverts the local changes: Syncthing fetches exactly these files again. Changes
that keep size and modification time are not noticed (that would need reading everything).

Limits: restoring needs a reachable holder. Versions on a device that never comes back are lost
unless another holder has them, too. The space of the versions at the holder counts
towards its used storage, but not towards the owner's quota.

### Former archive mode

Up to version 0.3 a folder could alternatively be backed up as a restic archive (fixed snapshots
on a schedule). It was removed; the state is kept on the branch `archive-mode`. Settings of
older versions (`mode`, `folder_id`, `adopted_from`, `share_id`, `schedule`, `excludes` …) are
ignored – such folders are backed up like all others from then on (new folder at the holders,
the old archive is removed there). Archive repositories of other devices without `mode:
realtime` are still held, but can no longer be fetched.

---

## 8. Recovery key

Everyone is responsible for their own key. **A password manager is a prerequisite.**

- One single recovery key per participant (160 random bits, as 8 groups of four `XXXX-XXXX-…`
  in Base32; lower case, spaces and 0/O, 1/I, 8/B are tolerated).
- The Syncthing folder password is derived from it via HMAC-SHA256. The user only sees the
  key; the derived password is shown for experts under "Details".
- The agent creates the key on first start; the setup wizard shows it and only continues once
  saving it in the password manager has been confirmed.
- Reinstall after a loss: enter the existing key in the wizard (deliberately no environment
  variable – the key does not belong in Compose files). It can only be replaced as long as
  nothing has been encrypted with it.
- Locally it is stored for automatic operation in `/config/secrets.json` (mode 600), with a second
  copy in `secrets.backup.json`. If a device that was set up can read neither, it does not create
  another key: Syncthing keeps running with its configuration, MeshDisk changes nothing and the web
  UI asks for the key (checked against the account in the own node file) or, on request, starts
  over with a new one.
- Copy at a holder + recovery key are enough for a restore.
- The group holds no keys or parts of them (deliberate decision: no Shamir or similar).

### What holders and the group see

Holders and the group must not be able to tell *what* someone backs up.

- Folder IDs are derived from the recovery key (`md-repo-<name>-<HMAC>`), without folder names.
- The Syncthing label transferred to the holders is neutral ("MeshDisk backup").
- `_mesh` only contains ID, size, number of copies and replica state per folder; no names or paths.
- The holder's disk only contains files encrypted by Syncthing with encrypted names.
- Inevitably visible: whom the copy belongs to, total size, number and approximate size of the
  files and when something changes.

---

## 9. Procedures

### Joining
1. The new member starts the container and gets its device ID.
2. An existing member invites it (invite code or device ID) → `_mesh` is shared.

Invite codes: `meshdisk:` + Base64 of `{"s": secret, "m": [device IDs], "a": {id: address}}`.
The secret has 128 bits; an Ed25519 key pair is derived from it (HKDF, label
`meshdisk/invite`). The inviting device keeps only the public key and publishes it in its node
file (`open_invites: [{key: "mdinv1:…", name, expires}]`, 7 days). The new device connects to
the devices in `m` – the most reliable ones (connected right now first, then always on, then the longest running) – and
shows `[meshdisk-invite:<key>.<signature over its device ID>]` in its device name. **Any member**
checks the signature against the published key and invites it; the invitation names the code
(`invites/<id>.json`: `code`), after that nobody accepts it again. The inviter need not be
online.
3. The agent writes `nodes/<id>.json`, all agents recompute the placement.
4. Setup wizard: save the recovery key (confirm), set folders, copies, trash period, storage
   and bandwidth.
5. First backup, distribution to the assigned hosts.

### Leaving
Right away, like a failure announced in advance: the device writes its removal entry, waits
until one member has it (at most 10 seconds, not at all if nobody is connected), then
disconnects and deletes everything of the group, including the copies it held for others.
Copies nobody knows any more (left behind by versions up to 0.6.3) are deleted after 24 hours as a
connected member of a group – not on a device without a group, which may hold the last copy.
The copies are not moved first – the group has to cope with a device dropping out at any time
anyway and redistributes them among the remaining members.

### Recovery (total loss)
Procedure from the user's point of view (web UI *Restore → Backups of your other devices*):
1. Set up a new device. In the wizard choose "Replace a lost device" and enter the **emergency
   code** from the emergency card (or only the recovery key – then with an invite code or in the
   local network). The device connects to the devices on the card and is admitted as a device of
   the account; the "What to back up" step is skipped, the group step shows the backups found,
   and after finishing *Restore* opens directly.
2. The old device's backups appear with their size; **Download** fetches them from the holders,
   decrypted, as normal files into a new folder `restored-…` in a folder the user chooses.
3. Put the files back in place and select the folders again under *What to back up* – they are
   transferred to the holders again as new folders.
4. **Mark as lost**: the old device counts as *gone* right away; the copies it held for others
   are redistributed (without waiting for the 7 or 30 day deadlines). Its own backups stay with
   the holders.

Emergency card (*Settings → Recovery key*): `MESHDISK1:<key>:<id>:<id>:<id>:<check>` – the
recovery key and up to three device IDs (Base32 without dashes and without Syncthing's check
characters, a 4-character checksum of its own; upper case only, so it fits a QR code of version
8). Devices on it: always on first, devices of other accounts before own ones (they are not lost
in the same fire), then the longest running. The card on paper cannot change: the device keeps
`card: {ids, made}` in its node file, and every device of the account warns when only one of the
devices on the newest card is still there (seen within 30 days) or none.

Technology – how do the holders know they may trust the new device?
- The replacement device has the recovery key, so it signs its device ID with the account key
  (`account_sig`). Holders check it against the account ID of the old device.
- Folders it wants back are listed in `recovering`. The holders then additionally share these
  folders with it (still `receiveencrypted` on their side).
- The replacement device creates the folder as **receiveonly with the folder password**:
  Syncthing decrypts on receipt, `syncthing decrypt` is not needed. Target: the new folder
  `restored-…`.
- *Remove for good* (lost device of the own account) is only possible once all its backups have
  been fetched completely – removing it also removes its backups at the holders.
- *Mark as lost*: `retired: [<old device>]`; only valid from a device of the same account.
- Observed (Syncthing 2.1): the receiveonly download can also get stuck with "pull: no such
  file". The healer restarts it like the replicas.

---

## 10. Agent – main loop

```
every N seconds:
  1. write own heartbeat + status to _mesh/nodes/<id>.json (signed) - only if the status
     changed, heartbeat_interval_s has passed or the file is not the one written last
  2. read all nodes/*.json + group.json (check signatures)
  3. compute the desired state (placement, quota, states)
  4. align the Syncthing config via REST (devices, shares, folder types, passwords)
  5. check/enforce the encryption rules
  6. heal stuck folders, repair damaged copies, real-time duties (version lists, requests)
```

Additionally: the web UI.

---

## 11. Scope

- 2–6 participants, 0.5–2 TB each
- Setup: start the Compose file, join with an invite code
- Everyday use: no effort as long as no warning appears

---

## 12. Open points

- A space-saving mode for documents (deduplicated snapshots) could come back later; the former
  restic archive is on the branch `archive-mode`.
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

Source data and replicas of others are separate paths (`/sources`, `/data/hold`). So e.g. the
own folder can be on the SSD and the storage provided for the group on a large, slow HDD.

## 13. Next steps

1. ~~Test environment with several Syncthing containers~~ (testbed)
2. ~~Agent prototype~~ (first Python, Go since 0.2)
3. ~~Enforced encryption + moving replicas~~
4. ~~Trash via versions at the holders~~
5. Notifications, test restore, Windows/macOS packages
