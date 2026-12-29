# ADR-036: A swap file for servers with little memory

Status: Accepted
Date: 2026-12-29
Changes: OPS-001. Uses the line of [ADR-033](ADR-033-limits-for-many-websites.md)

## Context

The README names 1 GB of memory as enough for trying Redgres. Rented servers come without swap. On one with 1 GB (932 MB as the kernel counts them, Ubuntu 24.04) the installation went well. Then `redgres terminal on` checked the password, which takes 128 MB for a moment, and Linux ended it. After that the server stood still for more than five minutes, and not even SSH answered: pgAdmin (about 200 MB), Redis Insight (150 MB), PostgreSQL, Docker and the update job of the system do not fit together.

Without swap Linux can only make room by dropping what it can read from the disk again. That is the code of the programs that run, and so all of them wait for the disk all the time. With a swap file of 1 GB, made by hand before the installation, the same server passed the whole test. 550 MB of it were in use, nothing was ended and SSH was quick.

## Decision

1. **Who gets one:** a server with less than 4 GB of memory (3,500,000 kB as the kernel counts them, the line of ADR-033) and without any swap.
   - 1 GB does not work without it.
   - 2 GB profit, too. They show about 1920 MB, or 1700 on AlmaLinux, which keeps a part for itself, and Redgres takes half of that before there is a website. On such an AlmaLinux 9 `dnf check-update` alone left 210 MB free, with 311 MB in the swap file.
   - 4 GB have room for such peaks and would only lose a part of the disk. AlmaLinux shows 3559 MB there, which is above the line.
   - "Any swap" is a file, a partition or zram that is on, and an entry in `/etc/fstab` that is off. Whoever set that up has decided it.
2. **1 GB, one size for all.** The most that a server with 1 GB had in it was 619 MB (AlmaLinux 9, `dnf` beside the password check). More would only make a server that is too small slow for longer before it says so. The disk must have it free, and the 4000 MB that an installation needs, too: 5024 MB in `/var/lib`. Else there is one line that says so. A file of ours that nobody uses, from an uninstall or from a run that was cut off, is no reason against it: it goes first.
3. **`/var/lib/redgres.swap`, `root:root 0600`**, beside the other folders of Redgres and in none of them, because some of those belong to the web process. `fallocate` makes it at once: ext4 and XFS take such a file as swap on every kernel of the seven systems (tried with 5.14 and 6.1). There is no dash in the name, because systemd would write it as `\x2d` in the name of the unit.
4. **A unit of its own, not `/etc/fstab`:** `var-lib-redgres.swap.swap`, for `swap.target`. It goes away without a change in a file that belongs to the owner. At the start of the server it waits until the disk is writable (`systemd-remount-fs.service`), because Linux takes no swap file from one that is read only.
5. **First of all.** It is made before the first package, so the installation has it. Its line stands above the questions and in a dry run.
6. **SELinux** needs nothing more: `mkswap` gives the file the label `swapfile_t` by itself, and systemd may turn it on, at a start of the server too. Nothing was denied on AlmaLinux 9 with SELinux enforcing, also with the label of `/var/lib` on the file.
7. **Where it does not work, everything else goes on**, with one line. In a container (`systemd-detect-virt -c`) nothing is tried: swap belongs to the server below, and a container with many rights would change that one. Where Linux refuses the file (Btrfs without preparation, ZFS, overlay), the file and the unit are removed again.
8. **Decided once.** The `manifest` of the installer keeps `swap=made`, `preexisting` or `refused`. With any of them, no update, no `--repair` and no second run looks again. So a file that the owner removed stays away, and so does one where his own swap went. `preexisting` is only swap that `/etc/fstab` names. Other swap that is on can be gone after the next restart, as after a `swapon` by hand, so it is not written down: as long as it is on, nothing happens, and an update that finds none makes the file. A container and a full disk are not written down either, because both can change.
9. **An update brings it, once,** to a server that an older version installed. These are the servers that stand still today, their owners do not know why, and an update needs the most memory itself. It is made before the images are downloaded, and the end of the update says what it is and which two commands remove it for good. When an update does not get there, the next one that does says it. Only servers with a `manifest` get it: with `--app-only` Redgres is a guest beside programs of somebody else. A rollback leaves it.
10. **`vm.swappiness` stays as it is.** Swap does not make PostgreSQL slower here, it makes it faster: Linux moves out what pgAdmin and Redis Insight do not use and has more room for the data. On Debian 12 with 1 GB, a database of 606 MB and 8 clients, each measured twice for 40 seconds, in the order 60, 10, 1, no swap:

    | | read, transactions a second | write | first page of pgAdmin afterwards |
    |---|---|---|---|
    | no swap | 11,400 and 11,050 | 2270 and 2260 | 0.1 s |
    | `swappiness` 60, as the systems have it | 16,000 and 15,000 | 2430 and 2260 | 0.6 to 1 s |
    | 10 | 15,900 and 13,800 | 2260 and 2380 | 0.3 s |
    | 1 | 15,700 and 14,700 | 2410 and 2330 | 0.1 s |

    About 40 MB of all processes of PostgreSQL were in the swap file. A lower value brings nothing for that, and it would be a second change of the server, for every program on it.
11. **The uninstall removes it** after the databases and the programs, when the memory is free. The unit goes first, so after the next restart it is off in any case. `swapoff` moves what is in it back into the memory. When that does not fit, Linux ends `swapoff` before it is done and no other program (tried on Debian 12 with 429 MB in the file and 47 MB available). That only slows the server down, so it is not tried then: the uninstall goes on to its end, says that the file is left, and names the command that deletes it after a restart. An installation before that restart takes the file over and gives it its unit again. `--app-only` keeps the file, because the databases stay. The clean-up of the console (ADR-020) does not know it and does not touch it.

## Consequences

- A server with 1 GB can be tried, and is slow while it swaps. It is still too small for websites.
- 1 GB of the disk is gone on servers below 4 GB.
- **What is in the memory can now be on the disk:** pages of PostgreSQL, Redis and the console, and passwords and keys among them. The file is only for root, like the memory, and lies on the same disk as the vault key and the backups. A snapshot of the server at its provider has it with everything else. It is deleted with the uninstall, and not overwritten.
- A server that has it uses it for what nobody needed for a long time, too. So "swap in use" on the page **Live stats** is nothing bad by itself.
- After a restart it is there before the databases start.

## Alternatives

- **A line in `/etc/fstab`.** The usual place, but a file of the owner, which an uninstall would have to change without breaking what else is there.
- **A size that follows the memory** (the same as the memory, or twice). Nothing came near the first GB, and one number is easier to explain.
- **zram** needs no disk, but takes a part of the memory that is missing, and time of the one processor.
- **Smaller parts on small servers:** no pgAdmin and no Redis Insight below 2 GB. That takes away a part of what somebody wants to try.
- **Only advice in the documentation.** The server stands still before anybody reads it.
- **Only new servers.** See point 9.
- **Swap forbidden for the console** (`MemorySwapMax=0` in its unit), so that no password of it gets to the disk. Its memory would then stay where there is too little of it. And PostgreSQL and Redis, which hold the data, would still be in the file.
