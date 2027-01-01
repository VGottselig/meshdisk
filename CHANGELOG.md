# Changelog

What changed in each MeshDisk version. The app shows this list under Settings → Updates; the
German version is CHANGELOG.de.md. A release needs a section `## X.Y.Z` here – the pipeline
takes it as the release notes on GitHub.

## 0.6.4 (2027-01-01)

### Fixed
- **A replacement copy starts sooner:** while a device was off, MeshDisk restarted the folder for
  it every 10 minutes – pointless, and it blocked the same repair for the device taking over, whose
  copy could stay at 0 % for up to 10 minutes. Now only connected devices count.
- **Leaving a group really deletes the copies of the others:** they stayed on the disk, encrypted
  and invisible in the app. Leftovers from earlier are removed once the device has been a member
  of a group for a day.
- **Damaged copies are repaired:** if files of a copy vanished or changed on the holder's disk, the
  owner still saw 100 % and nobody fetched them again. Now the copy no longer counts as complete,
  and the holder fetches exactly these files again as soon as the owner is connected.
- **A warning when a folder cannot be backed up,** for example because its disk is not connected.
  The copies were kept before, too, but nothing told you that the backup stood still.
- **Folders mounted read-only (`:ro` in Docker) no longer empty their copies:** if the disk was
  missing when MeshDisk started, the holders took all files for deleted and only kept them as old
  versions until the trash period was over. Now the folder stays stopped until the disk is back.
- **A holder's missing disk is noticed:** if the disk with the copies was not connected or broken,
  the owner still saw 100 %. Now these copies no longer count, both sides get a warning, and if the
  disk stays away as long as it takes to consider a device lost, another member takes over. For
  that, all devices of the group need this version.
- **A warning when files cannot be read:** files without read permission were missing in the backup,
  although it was shown as complete. A `.stignore` file that excludes files is shown, too.
- **Devices with a clock that is ahead** no longer count as online after they have failed.
- **Invite codes and emergency cards name devices that are there:** devices that had been off for up
  to a week could take all three places, and nobody could join with the code.
- **A warning when a storage location is full** and copies of others cannot be completed, or when the
  disk with MeshDisk's own data is full.
- **The recovery key is never replaced silently:** if the stored key was damaged, e.g. by a power
  cut, MeshDisk created a new one that no longer matched your emergency card. Now there is a
  second copy, and if both are lost MeshDisk asks for the key.
- **No endless loop after someone leaves:** devices that had joined with an invite code or an
  emergency card naming the former member connected and removed it again in every cycle, which
  disturbed the exchange in the group.
- **Warnings that name folders stay on your device:** notices about shared folders were published
  in the status the group can read.

## 0.6.3 (2026-12-31)

### Fixed
- **A copy could be deleted although its owner was still in the group:** if the status file of a
  member could not be read for a moment, a holder took that for leaving, deleted the member's copy
  including its old versions and transferred it again right after. Now only a signed removal ends
  a membership. In addition a holder waits an hour before it deletes a copy.
- **Old versions survive when a copy moves to another member** (for example because someone new
  joined): the previous holder keeps them until the trash period is over, and they stay available
  under *Restore*. For this, both your device and the holder need this version.

## 0.6.2 (2026-12-26)

### Changed
- **Much quieter in the background:** a device passes its status on to the group only when
  something has changed, and otherwise every 15 minutes – no longer every 30 seconds. That saves
  network traffic, log entries and writes to SD cards and disks. It takes full effect once all
  devices of the group are updated; old and new versions work together.

## 0.6.1 (2026-12-13)

### New
- **Versions in the group view:** every member shows which MeshDisk version it runs; a version
  that differs from this device is highlighted – handy to see who still has to update.

## 0.6.0 (2026-12-13)

**Update all devices of the group:** devices now prove their account and invitations with
signatures; older versions do not understand them (account devices, invite codes and the
search in the local network fail between old and new versions).

### New
- **Emergency card:** your recovery key plus a few devices of the group, as text and QR code to
  print (*Settings → Recovery key*). After a total loss a new device finds the group with it and
  is let in as your device – no invitation needed. MeshDisk warns when the devices on the card
  are gone.
- **Account key:** every device carries a signature of its account that any member can check.
  Another device of yours or a replacement is let in by any member – not only by your own
  devices.
- **Invite codes work while you are offline:** any member that is online lets the new member
  in. The code names the devices of the group that are most likely reachable (always on first).
- **Your folders on your other devices without setting anything up:** a second device of your
  account sees all backed-up folders of your other devices and takes whichever it wants as
  normal files, synced in both directions (*My folders → Folders of your other devices*). The
  device that backs them up no longer needs a tick per folder.
- **Another device of your own joins by itself in the local network:** after entering the
  recovery key it finds your other devices there – no invite code needed. Elsewhere the
  emergency code or an invite code.
- **MSIX updates itself:** installed from `https://meshdisk.com/MeshDisk.appinstaller`, Windows
  checks for a new MeshDisk at every start and in the background and installs it on its own.

### Fixed
- **Update notice:** with the MSIX package the download button offers `MeshDisk.msix` instead of
  the installer, which would have installed MeshDisk a second time.

## 0.5.2 (2026-12-09)

### New
- **Portable version for Windows:** `MeshDisk-portable.zip` – unpack anywhere, for example on a
  USB stick, and start `MeshDisk.exe`. The data stays in the folder `data` next to it, nothing
  is installed. An available update points to the zip again.

### Changed
- **Downloads:** website and README explain what `MeshDisk.cer` is for – Windows installs the
  MSIX package only once this certificate is trusted.
- **Pipeline:** all GitHub Actions run on Node 24.

### Fixed
- **Setup:** skipping the recovery key step no longer blocks finishing the setup ("Please
  confirm first that the recovery key is saved"). The banner keeps reminding until it is saved.
- **MSIX package:** uses the same data folder `%LOCALAPPDATA%\MeshDisk` as `MeshDisk-Setup.exe`
  instead of a separate package folder – it no longer starts as a new device, and uninstalling
  it keeps what MeshDisk holds for others. Needs Windows 10 1903 or later.

## 0.5.1 (2026-12-09)

### Fixed
- **Windows download:** `MeshDisk-Setup.exe` and the MSIX package are part of the release
  again – in 0.5.0 they were missing because the Windows build failed.
- **Release notes:** every release shows its changelog entry, even if one of the builds fails.

## 0.5.0 (2026-12-09)

### New
- **Windows app:** MeshDisk runs in the notification area – the icon shows the state at a
  glance (green protected, blue busy, red notice). Installer `MeshDisk-Setup.exe` or the MSIX
  package, Syncthing included, start with Windows optional.
- **Linux app:** the same as a .deb package for PCs (amd64) and Raspberry Pi (arm64 and 32-bit
  armhf), with tray icon and start on sign-in.
- **Docker image** also for 32-bit Raspberry Pi OS (arm/v7).
- **Update check:** MeshDisk asks GitHub twice a day whether a newer version exists and shows
  it with a download link. Can be switched off under Settings → Updates.
- **What's new:** this list, in the app under Settings → Updates.
- **Joining shows its progress:** the code field gives way to a progress bar that can be
  cancelled at any time.

### Changed
- Joining a group only works with an invite code – inviting by device ID (with confirmation
  on both sides) is gone.
- Leaving a group takes at most 10 seconds and no longer waits for the redistribution – the
  others rebuild the copies among themselves, as after a failure. "Remove for good" is gone.
- After leaving, the device gets a new device ID, so it can join the same group again later.
- Every step of the setup wizard can be skipped; everything can be changed later.
- Availability is called "Always on" / "Sometimes off".

### Fixed
- An invite code that was already used or has expired is reported instead of waiting forever.
- Syncthing always ends together with MeshDisk, even after a crash.
- Joining again while a join is pending no longer leaves the current group.
- Resetting a copied configuration moves it completely or not at all.
- Leaving no longer hangs forever when the other members are gone.
- Members show "online" only while connected, otherwise "not connected" with the last contact.

## 0.4.0 (2026-12-07)

### New
- New web interface: overview with status and key figures, folder tiles with copy rings,
  graph of who backs up at whom, members by account, storage per owner. English and German.
- Restoring asks where to: MeshDisk always creates a new folder `restored-…` and never
  overwrites anything.
- Live demo at livedemo.meshdisk.com.

### Changed
- One backup mode: every folder is transferred continuously, the others keep deleted and
  overwritten versions for the trash period. The archive mode (restic) is gone.
- Leaving a group leaves no traces on the device.
- Images only on Docker Hub, published for version tags.
