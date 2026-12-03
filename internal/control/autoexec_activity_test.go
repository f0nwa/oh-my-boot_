package control

import (
	"testing"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

func TestAutoexecTFTPTransferShowsFirmwareNetworkStepAndIPXEStage(t *testing.T) {
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	mac := "a4:bb:6d:14:cb:f7"
	dhcp := []agent.DHCPEvent{
		{At: base, Kind: "DHCPDISCOVER", MAC: mac},
		{At: base.Add(time.Second), Kind: "DHCPACK", MAC: mac, IP: "10.30.0.103"},
		{At: base.Add(2 * time.Second), Kind: "tftp-sent", IP: "10.30.0.103", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/snponly-shim.efi"},
		{At: base.Add(3 * time.Second), Kind: "tftp-sent", IP: "10.30.0.103", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/snponly.efi"},
		{At: base.Add(4 * time.Second), Kind: "tftp-sent", IP: "10.30.0.103", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/autoexec.ipxe"},
	}

	rows := machineRowsWith(nil, dhcp, installLog{}, nil, base.Add(10*time.Second))
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	if rows[0].Stage != "ipxe" {
		t.Fatalf("stage=%q, want ipxe", rows[0].Stage)
	}
	if rows[0].Firmware != "UEFI" {
		t.Fatalf("firmware=%q, want UEFI", rows[0].Firmware)
	}

	sessions := machineSessionsWith(mac, nil, dhcp, installLog{}, nil, base.Add(10*time.Second))
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions, want 1", len(sessions))
	}
	foundStep := false
	for _, st := range sessions[0].Steps {
		if st.Raw == "/srv/omb/tftp/ipxeboot/x86_64-sb/autoexec.ipxe" {
			foundStep = true
			if st.Stage != "iPXE" || st.Text != "iPXE взял настройки сети прошивки" || st.Failed {
				t.Fatalf("unexpected autoexec step: %+v", st)
			}
		}
	}
	if !foundStep {
		t.Fatalf("autoexec.ipxe step not found in session: %+v", sessions[0].Steps)
	}
}

func TestAutoexecTFTPFailureDoesNotMarkBootAsLoaderFailedWhenMenuOpens(t *testing.T) {
	base := time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)
	mac := "a4:bb:6d:14:cb:f7"
	dhcp := []agent.DHCPEvent{
		{At: base, Kind: "PXE", MAC: mac, IP: "10.30.0.13"},
		{At: base.Add(time.Second), Kind: "tftp-sent", IP: "10.30.0.13", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/snponly-shim.efi"},
		{At: base.Add(2 * time.Second), Kind: "tftp-sent", IP: "10.30.0.13", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/snponly.efi"},
		{At: base.Add(3 * time.Second), Kind: "tftp-failed", IP: "10.30.0.13", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/autoexec.ipxe"},
		{At: base.Add(4 * time.Second), Kind: "tftp-sent", IP: "10.30.0.13", Detail: "/srv/omb/tftp/ipxeboot/x86_64-sb/autoexec.ipxe"},
	}
	httpEvents := []boot.Event{
		{At: base.Add(5 * time.Second), Kind: "menu", MAC: mac, RemoteAddr: "10.30.0.13:49152", Path: "/boot/menu.ipxe", Status: 200},
	}

	rows := machineRowsWith(httpEvents, dhcp, installLog{}, nil, base.Add(10*time.Second))
	if len(rows) != 1 || rows[0].Stage != "menu" {
		t.Fatalf("expected menu stage, got %+v", rows)
	}
	sessions := machineSessionsWith(mac, httpEvents, dhcp, installLog{}, nil, base.Add(10*time.Second))
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions, want 1", len(sessions))
	}
	for _, st := range sessions[0].Steps {
		if st.Failed {
			t.Fatalf("expected retried autoexec failure to be cleared, got failed step: %+v", st)
		}
	}
}

func TestLoaderStageDoesNotTreatAutoexecAsLoaderOrShim(t *testing.T) {
	if got := loaderStage("/srv/omb/tftp/ipxeboot/x86_64-sb/autoexec.ipxe"); got != "ipxe" {
		t.Fatalf("loaderStage(autoexec.ipxe)=%q, want ipxe", got)
	}
	if got := loaderStage("/srv/omb/tftp/ipxeboot/x86_64-sb/snponly-shim.efi"); got != "loader_shim" {
		t.Fatalf("loaderStage(snponly-shim.efi)=%q, want loader_shim", got)
	}
	if got := loaderStage("/srv/omb/tftp/ipxeboot/x86_64-sb/snponly.efi"); got != "loader" {
		t.Fatalf("loaderStage(snponly.efi)=%q, want loader", got)
	}
}
