---
slug: quick-start
section: start
order: 20
title: "Quick Start: From Install to First Boot"
summary: Step-by-step path to bring up a new OMB server — from checking services to booting the first client over the network.
keywords: [quick start, setup, first run, publish, checklist]
---

This guide covers the minimal sequence of steps on an installed OMB server to bring your first client machine to the boot menu and start an installation.

## Step 1. Check services and system time

Open [System → Overview](/system) and verify that all services are running and the server date and time zone are correct. Incorrect time breaks TLS certificate validation, 2FA (TOTP), and domain authentication.

If needed, verify the services from the server shell:

```bash
systemctl is-active omb-control omb-boot omb-images omb-agent omb-dnsmasq postgresql smbd
```

All seven services must return `active`.

## Step 2. Configure the PXE network

If you already selected a PXE interface and DHCP mode (`Proxy DHCP` or `Full DHCP`) during the initial `omb-setup` wizard, both `omb-dnsmasq` and Samba (`smbd` and `/etc/samba/smb.conf`) are already configured and running automatically — you only need to review the values.

If setup was deferred or you need to change the settings, open [System → Network](/network).

1. On **Network & DHCP**, select the PXE interface, server IP address, and DHCP mode. Choose **Full DHCP** if OMB assigns addresses on a dedicated network, or **Proxy DHCP** if another server already assigns them.
2. On **Access & endpoints**, check the menu URL (`http://<IP>:8080/boot/menu.ipxe`) and TFTP directory (`/srv/omb/tftp`).
3. On **Bootloader & WinPE**, keep the defaults for your first boot. If the client fails to open the menu, see [UEFI driver settings](/wiki/pxe-network-and-drivers).

Click **Save**, review the changes, and click **Apply**. Check the result in **Operations** before booting the client.

## Step 3. Add ISO images

Open [System → Storages](/storages). The local storage `/var/lib/omb/images/iso` is already connected. Connect SMB or NFS network storages if needed, or enable the local file server (SMB `[iso]` / SFTP `:2022`).

On [Library → Images](/images), click “Upload ISO” and add a file from your computer or from a URL. Once the file appears, select “Check ISO” in its `☰` row menu. OMB detects the image type (Windows, Ubuntu, Debian, RHEL/Fedora, RED OS, Astra Linux, ALT Linux, service Live Linux, Strelec, custom WinPE, or Memtest86+ x64) and reads any `install.wim` edition indexes. [Ways to add images](/wiki/storages-and-file-server).

## Step 4. Create a boot and publish the menu

1. If needed, prepare an answer file under [Library → Installation scripts](/answers) and upload NIC or storage controller drivers under [Library → Drivers](/drivers).
2. Open [Library → Boots](/installations) and click “New boot” (`/installations/new`): choose a source on the **ISO image** tab (with `All / Windows / Linux / Service` filters), **Windows WIM build**, or **Custom WinPE**, optionally attach an installation script and open the **Advanced** card for WinPE/OS drivers and software packages or bundles; in the right panel, review **Name** and **Folder** and click **Create and add to menu** (or **Create without menu**).
3. Add the boot to the menu draft, open [Menu](/menu), arrange the item order, check the iPXE screen preview, and click “Publish menu”.

Open **Operations** and wait for publication to finish. Clients receive the previous menu until then.

## Step 5. Test a client boot

Boot a client machine over the network (PXE) and open [Activity](/). You will see each stage in real time: DHCP request, TFTP download of the bootloader (`undionly.kpxe` for BIOS, `ipxe-shim.efi` or `snponly-shim.efi` for UEFI), loading `menu.ipxe`, and the selected installation item.

If a UEFI Secure Boot client downloads shim but never requests the next EFI file and the Activity screen shows “Firmware rejected the loader”, see [Secure Boot, iPXE shim 16.1, and UEFI CA Keys](/wiki/secure-boot).
