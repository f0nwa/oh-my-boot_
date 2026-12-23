package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/autoinstall"
	"omb/internal/boot"
	"omb/internal/drivers"
	"omb/internal/images"
	"omb/internal/localstorage"
	"omb/internal/network"
	"omb/internal/secureboot"
)

type BootStatus struct {
	Ready  bool   `json:"ready"`
	SHA256 string `json:"sha256"`
}
type AgentStatus struct {
	Applied   bool   `json:"applied"`
	Mode      string `json:"mode"`
	Interface string `json:"interface"`
}
type BootClient struct{ http *http.Client }
type AgentClient struct{ http *http.Client }
type ImagesClient struct{ http *http.Client }

func socketHTTP(path string) *http.Client {
	return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
}
func NewBootClient(path string) *BootClient { return &BootClient{http: socketHTTP(path)} }
func NewAgentClient(path string) *AgentClient {
	client := socketHTTP(path)
	client.Timeout = 5 * time.Minute
	return &AgentClient{http: client}
}

func (c *AgentClient) ImportDriverPackage(ctx context.Context, body io.Reader, size int64) (drivers.Inventory, error) {
	var inventory drivers.Inventory
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/winpe-drivers/import", io.NopCloser(body))
	if err != nil {
		return inventory, err
	}
	req.ContentLength = size
	client := &http.Client{Transport: c.http.Transport, Timeout: 10 * time.Minute}
	res, err := client.Do(req)
	if err != nil {
		return inventory, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return inventory, fmt.Errorf("driver import: %d %s", res.StatusCode, string(message))
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&inventory)
	return inventory, err
}

func (c *AgentClient) CheckDriverPackage(ctx context.Context, hash string) error {
	body, err := json.Marshal(map[string]string{"sha256": hash})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/winpe-drivers/check", body, nil)
}

func (c *AgentClient) ExportDriverPackages(ctx context.Context, items []agent.DriverExportItem) (io.ReadCloser, error) {
	body, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/winpe-drivers/export", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: c.http.Transport}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound {
		_ = res.Body.Close()
		return nil, os.ErrNotExist
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		_ = res.Body.Close()
		return nil, fmt.Errorf("driver export: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return res.Body, nil
}

func (c *AgentClient) PrepareDriverConfig(ctx context.Context, req agent.DriverBuildRequest) (agent.DriverBuildResult, error) {
	var result agent.DriverBuildResult
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Minute}
	err = localCall(ctx, client, "POST", "/winpe-drivers/prepare", body, &result)
	return result, err
}

func (c *AgentClient) CheckDriverConfig(ctx context.Context, check agent.DriverBuildCheck) error {
	body, err := json.Marshal(check)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 5 * time.Minute}
	return localCall(ctx, client, "POST", "/winpe-drivers/check-config", body, nil)
}

func (c *AgentClient) RemoveDriverConfig(ctx context.Context, id int64, key string, removeWIM bool) error {
	body, err := json.Marshal(struct {
		ID        int64  `json:"id"`
		WIMKey    string `json:"wim_key"`
		RemoveWIM bool   `json:"remove_wim"`
	}{id, key, removeWIM})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/winpe-drivers/remove-config", body, nil)
}

func (c *AgentClient) DriverConfigWIMKey(ctx context.Context, id int64) (string, error) {
	var result struct {
		WIMKey string `json:"wim_key"`
	}
	err := localCall(ctx, c.http, "GET", "/winpe-drivers/config-key/"+strconv.FormatInt(id, 10), nil, &result)
	return result.WIMKey, err
}

func (c *AgentClient) RemoveWindowsProfile(ctx context.Context, id int64) error {
	body, err := json.Marshal(map[string]int64{"id": id})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/windows-iso/remove", body, nil)
}

func (c *AgentClient) RemoveWindowsAnswer(ctx context.Context, id int64) error {
	body, err := json.Marshal(map[string]int64{"id": id})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/windows-answer/remove", body, nil)
}

func (c *AgentClient) PrepareWindowsISO(ctx context.Context, req agent.WindowsISORequest) (agent.WindowsISOResult, error) {
	var result agent.WindowsISOResult
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	err = localCall(ctx, c.http, "POST", "/windows-iso/prepare", body, &result)
	return result, err
}

func (c *AgentClient) InspectProfileBootWIM(ctx context.Context, profileID int64) (agent.WindowsWIMInfo, error) {
	var result agent.WindowsWIMInfo
	body, err := json.Marshal(map[string]int64{"id": profileID})
	if err != nil {
		return result, err
	}
	err = localCall(ctx, c.http, http.MethodPost, "/windows/profile/inspect-boot", body, &result)
	return result, err
}

func (c *AgentClient) PrepareBootImage(ctx context.Context, req agent.WindowsBootImageRequest) (agent.WindowsBootImageResult, error) {
	var result agent.WindowsBootImageResult
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 10 * time.Minute}
	err = localCall(ctx, client, http.MethodPost, "/windows/boot-image/prepare", body, &result)
	return result, err
}

func (c *AgentClient) RemoveBootImage(ctx context.Context, id int64) error {
	body, err := json.Marshal(map[string]int64{"id": id})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/windows/boot-image/remove", body, nil)
}

func (c *AgentClient) PrepareInstallImage(ctx context.Context, req agent.WindowsInstallImageRequest) (agent.WindowsInstallImageResult, error) {
	var result agent.WindowsInstallImageResult
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 10 * time.Minute}
	err = localCall(ctx, client, http.MethodPost, "/windows/install-image/prepare", body, &result)
	return result, err
}

func (c *AgentClient) RemoveInstallImage(ctx context.Context, id int64) error {
	body, err := json.Marshal(map[string]int64{"id": id})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/windows/install-image/remove", body, nil)
}

func (c *AgentClient) InspectUbuntuISO(ctx context.Context, req agent.WindowsISORequest) (agent.UbuntuISOInspection, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return agent.UbuntuISOInspection{}, err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Minute}
	var result agent.UbuntuISOInspection
	if err := localCall(ctx, client, http.MethodPost, "/ubuntu-iso/inspect", body, &result); err != nil {
		return agent.UbuntuISOInspection{}, err
	}
	if !ubuntuSourceDigest.MatchString(result.SHA256) || len(result.Sources) == 0 {
		return agent.UbuntuISOInspection{}, fmt.Errorf("invalid Ubuntu ISO inspection result")
	}
	return result, nil
}

func (c *AgentClient) InspectISO(ctx context.Context, req agent.WindowsISORequest) (agent.ISOInspection, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return agent.ISOInspection{}, err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Minute}
	var result agent.ISOInspection
	err = localCall(ctx, client, http.MethodPost, "/iso/inspect", body, &result)
	return result, err
}

func (c *AgentClient) PrepareUbuntuISO(ctx context.Context, req agent.UbuntuISORequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 20 * time.Minute}
	return localCall(ctx, client, http.MethodPost, "/ubuntu-iso/prepare", body, nil)
}
func (c *AgentClient) CheckWindowsISO(ctx context.Context, req agent.WindowsISORequest) (agent.WindowsISOResult, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return agent.WindowsISOResult{}, err
	}
	var result agent.WindowsISOResult
	if err := localCall(ctx, c.http, "POST", "/windows-iso/check", body, &result); err != nil {
		return agent.WindowsISOResult{}, err
	}
	return result, nil
}

func (c *AgentClient) RebindWindowsISO(ctx context.Context, req agent.WindowsISORequest) (agent.WindowsISOResult, error) {
	var result agent.WindowsISOResult
	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}
	err = localCall(ctx, c.http, http.MethodPost, "/windows-iso/rebind", body, &result)
	return result, err
}

func (c *AgentClient) RebindUbuntuISO(ctx context.Context, req agent.UbuntuISORequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: c.http.Transport, Timeout: 5 * time.Minute}
	return localCall(ctx, client, http.MethodPost, "/ubuntu-iso/rebind", body, nil)
}
func (c *AgentClient) PrepareWindowsAnswer(ctx context.Context, req agent.WindowsAnswerRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/windows-answer/prepare", body, nil)
}
func (c *AgentClient) CheckWindowsAnswer(ctx context.Context, req agent.WindowsAnswerCheck) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/windows-answer/check", body, nil)
}

// WindowsAnswerXML fetches a stored answer file; the hash must match.
func (c *AgentClient) WindowsAnswerXML(ctx context.Context, req agent.WindowsAnswerCheck) ([]byte, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/windows-answer/xml", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /windows-answer/xml: %d %s", res.StatusCode, string(message))
	}
	xml, err := io.ReadAll(io.LimitReader(res.Body, maxWindowsAnswerBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(xml)) > maxWindowsAnswerBytes {
		return nil, fmt.Errorf("local API /windows-answer/xml: answer file is too large")
	}
	return xml, nil
}

// NewImagesClient returns an Images API client whose request timeout exceeds
// images.spaceTimeout (3s) so slow SMB/NFS statfs calls degrade gracefully
// instead of aborting catalog reads.
func NewImagesClient(path string) *ImagesClient {
	client := socketHTTP(path)
	client.Timeout = 15 * time.Second
	return &ImagesClient{http: client}
}

func (c *ImagesClient) longClient() *http.Client {
	return &http.Client{Transport: c.http.Transport, Timeout: 30 * time.Second}
}

func (c *ImagesClient) Catalog(ctx context.Context) (images.Catalog, error) {
	var v images.Catalog
	err := localCall(ctx, c.http, "GET", "/catalog", nil, &v)
	return v, err
}

func (c *ImagesClient) Folders(ctx context.Context, id int64) ([]string, error) {
	var folders []string
	err := localCall(ctx, c.longClient(), "GET", "/storages/"+strconv.FormatInt(id, 10)+"/folders", nil, &folders)
	return folders, err
}

func (c *ImagesClient) UploadISO(ctx context.Context, id int64, folder, name string, body io.Reader, size int64) (images.UploadResult, error) {
	return c.UploadImage(ctx, id, folder, name, images.ImageKindISO, body, size)
}

func (c *ImagesClient) UploadImage(ctx context.Context, id int64, folder, name, expectedKind string, body io.Reader, size int64) (images.UploadResult, error) {
	return c.UploadImageWithOptions(ctx, id, folder, name, expectedKind, body, size, images.ReceiveOptions{})
}

func (c *ImagesClient) UploadImageWithOptions(ctx context.Context, id int64, folder, name, expectedKind string, body io.Reader, size int64, opts images.ReceiveOptions) (images.UploadResult, error) {
	var result images.UploadResult
	query := url.Values{"folder": {folder}, "name": {name}}
	if expectedKind != "" {
		query.Set("expected_kind", expectedKind)
	}
	if size < 0 {
		query.Set("stream", "1")
	}
	if opts.ChecksumAlgo != "" {
		query.Set("checksum_algo", opts.ChecksumAlgo)
		query.Set("checksum_value", opts.ChecksumValue)
	}
	path := "/storages/" + strconv.FormatInt(id, 10) + "/upload?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix"+path, io.NopCloser(body))
	if err != nil {
		return result, err
	}
	req.ContentLength = size
	client := &http.Client{Transport: c.http.Transport}
	res, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return result, fmt.Errorf("image upload: %d %s", res.StatusCode, string(message))
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result)
	return result, err
}

func (c *ImagesClient) Scan(ctx context.Context, id int64) error {
	body, err := json.Marshal(map[string]int64{"storage_id": id})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/scan", body, nil)
}

func (c *ImagesClient) CreateSMB(ctx context.Context, input images.ManagedStorageInput) (images.Storage, error) {
	var storage images.Storage
	body, err := json.Marshal(input)
	if err != nil {
		return storage, err
	}
	err = localCall(ctx, c.http, "POST", "/smb-storages", body, &storage)
	return storage, err
}

func (c *ImagesClient) MarkSMBError(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "POST", "/smb-storages/"+strconv.FormatInt(id, 10)+"/error", nil, nil)
}

func (c *ImagesClient) MarkSMBScanError(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "POST", "/smb-storages/"+strconv.FormatInt(id, 10)+"/scan-error", nil, nil)
}

func (c *ImagesClient) DeleteSMB(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "DELETE", "/smb-storages/"+strconv.FormatInt(id, 10), nil, nil)
}

func (c *ImagesClient) CreateNFS(ctx context.Context, input images.NFSStorageInput) (images.Storage, error) {
	var storage images.Storage
	body, err := json.Marshal(input)
	if err != nil {
		return storage, err
	}
	err = localCall(ctx, c.http, "POST", "/nfs-storages", body, &storage)
	return storage, err
}

func (c *ImagesClient) UpdateNFSVersion(ctx context.Context, id int64, version string) error {
	body, err := json.Marshal(map[string]string{"version": version})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/nfs-storages/"+strconv.FormatInt(id, 10)+"/version", body, nil)
}

func (c *ImagesClient) SetNFSUploads(ctx context.Context, id int64, enabled bool) error {
	body, err := json.Marshal(map[string]bool{"uploads_enabled": enabled})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/nfs-storages/"+strconv.FormatInt(id, 10)+"/uploads", body, nil)
}

func (c *ImagesClient) MarkNFSError(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "POST", "/nfs-storages/"+strconv.FormatInt(id, 10)+"/error", nil, nil)
}

func (c *ImagesClient) MarkNFSScanError(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "POST", "/nfs-storages/"+strconv.FormatInt(id, 10)+"/scan-error", nil, nil)
}

func (c *ImagesClient) DeleteNFS(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "DELETE", "/nfs-storages/"+strconv.FormatInt(id, 10), nil, nil)
}

func (c *ImagesClient) CreateLocalDir(ctx context.Context, input images.LocalDirStorageInput) (images.Storage, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return images.Storage{}, err
	}
	var storage images.Storage
	err = localCall(ctx, c.http, "POST", "/local-dir-storages", body, &storage)
	return storage, err
}

func (c *ImagesClient) DeleteLocalDir(ctx context.Context, id int64) error {
	return localCall(ctx, c.http, "DELETE", "/local-dir-storages/"+strconv.FormatInt(id, 10), nil, nil)
}

func (c *ImagesClient) RenameStorage(ctx context.Context, id int64, name string) error {
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		return err
	}
	err = localCall(ctx, c.http, "POST", "/storages/"+strconv.FormatInt(id, 10)+"/rename", body, nil)
	if err != nil && (strings.Contains(err.Error(), "409") || strings.Contains(err.Error(), "storage name already taken")) {
		return images.ErrStorageNameTaken
	}
	return err
}

func (c *ImagesClient) DeleteImage(ctx context.Context, id int64, path string) error {
	body, err := json.Marshal(map[string]string{"path": path})
	if err != nil {
		return err
	}
	return localCall(ctx, c.longClient(), "DELETE", "/storages/"+strconv.FormatInt(id, 10)+"/images", body, nil)
}

func (c *ImagesClient) CatalogSettings(ctx context.Context) (images.CatalogSettings, error) {
	var v images.CatalogSettings
	err := localCall(ctx, c.http, "GET", "/settings", nil, &v)
	return v, err
}

func (c *ImagesClient) SetCatalogSettings(ctx context.Context, s images.CatalogSettings) (images.CatalogSettings, error) {
	var v images.CatalogSettings
	body, err := json.Marshal(s)
	if err != nil {
		return v, err
	}
	err = localCall(ctx, c.http, "PUT", "/settings", body, &v)
	return v, err
}

func (c *ImagesClient) HashIndexStatus(ctx context.Context) (images.HashIndexStatus, error) {
	var v images.HashIndexStatus
	err := localCall(ctx, c.http, "GET", "/hash-index/status", nil, &v)
	return v, err
}

func (c *ImagesClient) StartMigration(ctx context.Context, srcID int64, path string, dstID int64) (*images.MigrationJob, error) {
	body, err := json.Marshal(images.MigrateRequest{
		SourceStorageID: srcID,
		Path:            path,
		TargetStorageID: dstID,
	})
	if err != nil {
		return nil, err
	}
	var job images.MigrationJob
	if err := localCall(ctx, c.longClient(), http.MethodPost, "/images/migrate", body, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (c *ImagesClient) ListMigrations(ctx context.Context) ([]*images.MigrationJob, error) {
	var list []*images.MigrationJob
	if err := localCall(ctx, c.http, http.MethodGet, "/images/migrations", nil, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (c *ImagesClient) GetMigration(ctx context.Context, id string) (*images.MigrationJob, error) {
	var job images.MigrationJob
	if err := localCall(ctx, c.http, http.MethodGet, "/images/migrations/"+url.PathEscape(id), nil, &job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (c *ImagesClient) CancelMigration(ctx context.Context, id string) error {
	return localCall(ctx, c.http, http.MethodDelete, "/images/migrations/"+url.PathEscape(id), nil, nil)
}

func (c *ImagesClient) FailMigration(ctx context.Context, id, errMsg string) error {
	body, err := json.Marshal(struct {
		Error string `json:"error"`
	}{Error: errMsg})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/images/migrations/"+url.PathEscape(id)+"/fail", body, nil)
}

func (c *ImagesClient) CommitDeleteSource(ctx context.Context, id string) error {
	return localCall(ctx, c.longClient(), http.MethodPost, "/images/migrations/"+url.PathEscape(id)+"/commit-delete-source", nil, nil)
}

func (c *AgentClient) Mount(ctx context.Context, key, server, share, subpath, username, password, domain string) error {
	body, err := json.Marshal(map[string]string{"key": key, "server": server, "share": share, "subpath": subpath, "username": username, "password": password, "domain": domain})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/smb/mount", body, nil)
}

func (c *AgentClient) SMBAccounts(ctx context.Context) (map[string]agent.SMBAccountInfo, error) {
	var accounts map[string]agent.SMBAccountInfo
	if err := localCall(ctx, c.http, "GET", "/smb/accounts", nil, &accounts); err != nil {
		return nil, err
	}
	return accounts, nil
}

func (c *AgentClient) EnableUpload(ctx context.Context, key, server, share, subpath string) error {
	body, err := json.Marshal(map[string]string{"key": key, "server": server, "share": share, "subpath": subpath})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/smb/enable-upload", body, nil)
}

func (c *AgentClient) Remove(ctx context.Context, key string) error {
	body, err := json.Marshal(map[string]string{"key": key})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/smb/remove", body, nil)
}

func (c *AgentClient) MountNFS(ctx context.Context, key, server, exportPath, version string) (bool, error) {
	body, err := json.Marshal(map[string]string{
		"key":         key,
		"server":      server,
		"export_path": exportPath,
		"version":     version,
	})
	if err != nil {
		return false, err
	}
	var res struct {
		Writable bool `json:"writable"`
	}
	err = localCall(ctx, c.http, "POST", "/nfs/mount", body, &res)
	return res.Writable, err
}

func (c *AgentClient) EnableNFSUpload(ctx context.Context, key, server, exportPath, version string) error {
	body, err := json.Marshal(map[string]string{
		"key":         key,
		"server":      server,
		"export_path": exportPath,
		"version":     version,
	})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/nfs/enable-upload", body, nil)
}

func (c *AgentClient) CheckNFSUpload(ctx context.Context, key string) (bool, error) {
	body, err := json.Marshal(map[string]string{
		"key": key,
	})
	if err != nil {
		return false, err
	}
	var res struct {
		Writable bool `json:"writable"`
	}
	err = localCall(ctx, c.http, "POST", "/nfs/check-upload", body, &res)
	return res.Writable, err
}

func (c *AgentClient) RemoveNFS(ctx context.Context, key string) error {
	body, err := json.Marshal(map[string]string{
		"key": key,
	})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/nfs/remove", body, nil)
}

func (c *AgentClient) LocalDisks(ctx context.Context) (agent.LocalDisksResponse, error) {
	var resp agent.LocalDisksResponse
	err := localCall(ctx, c.http, "GET", "/local-disks", nil, &resp)
	return resp, err
}

func (c *AgentClient) MountLocalDir(ctx context.Context, req agent.LocalMountRequest) (agent.LocalMountResult, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return agent.LocalMountResult{}, err
	}
	var res agent.LocalMountResult
	err = localCall(ctx, c.http, "POST", "/local-mounts/mount", body, &res)
	return res, err
}

func (c *AgentClient) RemoveLocalDir(ctx context.Context, key string) error {
	body, err := json.Marshal(map[string]string{
		"key": key,
	})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/local-mounts/remove", body, nil)
}

func (c *AgentClient) RelocateInfo(ctx context.Context) (agent.DataRelocateInfo, error) {
	var resp agent.DataRelocateInfo
	err := localCall(ctx, c.http, "GET", "/data-root/relocate-info", nil, &resp)
	return resp, err
}

func (c *AgentClient) StartRelocate(ctx context.Context, targetDir string) (localstorage.RelocateStatus, error) {
	body, err := json.Marshal(map[string]string{
		"target_dir": targetDir,
	})
	if err != nil {
		return localstorage.RelocateStatus{}, err
	}
	var st localstorage.RelocateStatus
	err = localCall(ctx, c.http, "POST", "/data-root/relocate", body, &st)
	return st, err
}

func (c *AgentClient) CleanupOldBackup(ctx context.Context) error {
	return localCall(ctx, c.http, "POST", "/data-root/cleanup-old", nil, nil)
}

const (
	defaultLocalCallResponseLimit       = 1 << 20
	osDriversScanResponseLimit          = 16 << 20
	osDriverPackContentsResponseLimit   = 64 << 20
)

func localCall(ctx context.Context, client *http.Client, method, path string, body []byte, out any) error {
	return localCallWithLimit(ctx, client, method, path, body, out, defaultLocalCallResponseLimit)
}

func localCallWithLimit(ctx context.Context, client *http.Client, method, path string, body []byte, out any, maxBytes int64) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("local API %s: %d %s", path, res.StatusCode, string(message))
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, maxBytes)).Decode(out)
}

// StageAutoinstall sends bounded user-data through Boot's private socket API.
func (c *BootClient) StageAutoinstall(ctx context.Context, id int64, digest string, userData []byte) (boot.AssetInfo, error) {
	var info boot.AssetInfo
	if len(userData) > boot.MaxAutoinstallUserDataSize {
		return info, fmt.Errorf("autoinstall user-data too large")
	}
	path := "/autoinstall/" + strconv.FormatInt(id, 10) + "/" + url.PathEscape(digest)
	err := localCall(ctx, c.http, http.MethodPut, path, userData, &info)
	return info, err
}

// CheckAutoinstall verifies both retained files without using the public route.
func (c *BootClient) CheckAutoinstall(ctx context.Context, id int64, digest string) (boot.AssetInfo, error) {
	var info boot.AssetInfo
	path := "/autoinstall/" + strconv.FormatInt(id, 10) + "/" + url.PathEscape(digest)
	err := localCall(ctx, c.http, http.MethodGet, path, nil, &info)
	return info, err
}

// StageMemtestAsset sends a BIOS+UEFI Memtest86+ pair through Boot's private socket API.
func (c *BootClient) StageMemtestAsset(ctx context.Context, sourceID int64, digest string, bin, efi []byte) (boot.MemtestAssetInfo, error) {
	var info boot.MemtestAssetInfo
	payload, err := json.Marshal(struct {
		Bin []byte `json:"bin"`
		EFI []byte `json:"efi"`
	}{Bin: bin, EFI: efi})
	if err != nil {
		return info, err
	}
	if len(payload) > boot.MaxMemtestPutBody {
		return info, fmt.Errorf("memtest payload too large")
	}
	path := "/memtest/" + strconv.FormatInt(sourceID, 10) + "/" + url.PathEscape(digest)
	err = localCall(ctx, c.http, http.MethodPut, path, payload, &info)
	return info, err
}

// StageLinuxShim uploads a signed UEFI bootx64.efi for a Linux source to omb-boot.
func (c *BootClient) StageLinuxShim(ctx context.Context, sourceID int64, isoSha string, shim []byte) (boot.LinuxShimInfo, error) {
	var info boot.LinuxShimInfo
	path := "/linux/shim/" + strconv.FormatInt(sourceID, 10) + "/" + url.PathEscape(isoSha)
	err := localCall(ctx, c.http, http.MethodPut, path, shim, &info)
	return info, err
}

// SyncLinuxInstallations pushes the published linux_iso configurations (Preseed + repo settings) to omb-boot.
func (c *BootClient) SyncLinuxInstallations(ctx context.Context, configs map[int64]boot.LinuxInstallationConfig) error {
	if configs == nil {
		configs = map[int64]boot.LinuxInstallationConfig{}
	}
	payload, err := json.Marshal(configs)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/linux/installations", payload, nil)
}

// PrepareLinuxISO asks omb-agent to extract kernel/initrd/shim or mount a Linux repo ISO.
func (c *AgentClient) PrepareLinuxISO(ctx context.Context, req agent.LinuxISOPrepareRequest) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/linux-iso/prepare", payload, nil)
}

// UnmountLinuxISO asks omb-agent to unmount and clean up extracted assets for a Linux source.
func (c *AgentClient) UnmountLinuxISO(ctx context.Context, sourceID int64) error {
	payload, err := json.Marshal(struct {
		ID int64 `json:"id"`
	}{ID: sourceID})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/linux-iso/unmount", payload, nil)
}

// ReadLinuxShim fetches the raw extracted bootx64.efi from omb-agent so omb-control can sign it.
func (c *AgentClient) ReadLinuxShim(ctx context.Context, sourceID int64, isoSha string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local/linux-iso/shim/"+strconv.FormatInt(sourceID, 10)+"/"+url.PathEscape(isoSha), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("agent read linux shim status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, boot.MaxLinuxShimBytes+1))
}

func (c *BootClient) Status(ctx context.Context) (BootStatus, error) {
	var v BootStatus
	err := localCall(ctx, c.http, "GET", "/status", nil, &v)
	return v, err
}
func (c *BootClient) CurrentMenu(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://unix/menu", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("boot menu unavailable: %d", res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 256<<10+1))
}
func (c *BootClient) Events(ctx context.Context, limit int) ([]boot.Event, error) {
	return c.EventsPaged(ctx, limit, nil, 0, "")
}
func (c *BootClient) EventsPaged(ctx context.Context, limit int, beforeTime *time.Time, beforeID int64, mac string) ([]boot.Event, error) {
	return c.EventsPagedQuery(ctx, limit, beforeTime, beforeID, mac, "")
}
func (c *BootClient) EventsPagedQuery(ctx context.Context, limit int, beforeTime *time.Time, beforeID int64, mac, q string) ([]boot.Event, error) {
	return c.EventsPagedFilter(ctx, limit, beforeTime, beforeID, mac, "", q)
}
func (c *BootClient) EventsPagedByKey(ctx context.Context, limit int, beforeTime *time.Time, beforeID int64, machineKey string) ([]boot.Event, error) {
	return c.EventsPagedFilter(ctx, limit, beforeTime, beforeID, "", machineKey, "")
}
func (c *BootClient) EventsPagedFilter(ctx context.Context, limit int, beforeTime *time.Time, beforeID int64, mac, machineKey, q string) ([]boot.Event, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("invalid event limit")
	}
	params := url.Values{}
	params.Set("limit", strconv.Itoa(limit))
	if beforeTime != nil && !beforeTime.IsZero() {
		params.Set("before_time", beforeTime.Format(time.RFC3339Nano))
	}
	if beforeID > 0 {
		params.Set("before_id", strconv.FormatInt(beforeID, 10))
	}
	if machineKey != "" {
		params.Set("machine_key", machineKey)
	} else if mac != "" {
		params.Set("mac", mac)
	}
	if q = strings.TrimSpace(q); q != "" {
		params.Set("q", q)
	}
	var v []boot.Event
	err := localCall(ctx, c.http, "GET", "/events?"+params.Encode(), nil, &v)
	return v, err
}
func (c *BootClient) Publish(ctx context.Context, script []byte) (string, error) {
	if len(script) > 256<<10 {
		return "", fmt.Errorf("menu too large")
	}
	var v struct {
		SHA256 string `json:"sha256"`
	}
	err := localCall(ctx, c.http, "POST", "/publish", script, &v)
	return v.SHA256, err
}
func (c *AgentClient) Status(ctx context.Context) (AgentStatus, error) {
	var v AgentStatus
	err := localCall(ctx, c.http, "GET", "/status", nil, &v)
	return v, err
}
func (c *AgentClient) Config(ctx context.Context) (network.Config, error) {
	var v network.Config
	err := localCall(ctx, c.http, "GET", "/config", nil, &v)
	return v, err
}
func (c *AgentClient) Apply(ctx context.Context, v network.Config) error {
	_, err := c.ApplyWithWinPE(ctx, v)
	return err
}

func (c *AgentClient) ApplyWithWinPE(ctx context.Context, v network.Config) ([]agent.DriverScriptUpdate, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var res struct {
		DriverUpdates []agent.DriverScriptUpdate `json:"driver_updates"`
	}
	if err := localCall(ctx, c.http, "POST", "/apply", payload, &res); err != nil {
		return nil, err
	}
	return res.DriverUpdates, nil
}

// MigrateWinPEShare triggers idempotent migration of legacy \\<IP>\ombisos
// paths to \\<IP>\ombwinpe in WinPE scripts and returns driver script hashes.
func (c *AgentClient) MigrateWinPEShare(ctx context.Context) ([]agent.DriverScriptUpdate, error) {
	var res struct {
		DriverUpdates []agent.DriverScriptUpdate `json:"driver_updates"`
	}
	if err := localCall(ctx, c.http, "POST", "/winpe-share/migrate", nil, &res); err != nil {
		return nil, err
	}
	return res.DriverUpdates, nil
}

// DHCPEvents returns the PXE dnsmasq log lines the Agent reads from journald.
func (c *AgentClient) DHCPEvents(ctx context.Context) ([]agent.DHCPEvent, error) {
	var v []agent.DHCPEvent
	err := localCall(ctx, c.http, "GET", "/dhcp-events", nil, &v)
	return v, err
}

// SMBSessions returns WinPE clients seen on the install share.
func (c *AgentClient) SMBSessions(ctx context.Context) (agent.SMBSessions, error) {
	var v agent.SMBSessions
	err := localCall(ctx, c.http, "GET", "/smb-sessions", nil, &v)
	return v, err
}

// Transfers returns the boot files being sent right now.
func (c *BootClient) Transfers(ctx context.Context) ([]boot.Transfer, error) {
	var v []boot.Transfer
	err := localCall(ctx, c.http, "GET", "/transfers", nil, &v)
	return v, err
}

// Journal reports the request log's size and cleanup setting.
func (c *BootClient) Journal(ctx context.Context) (boot.JournalState, error) {
	var v boot.JournalState
	err := localCall(ctx, c.http, "GET", "/journal", nil, &v)
	return v, err
}

// JournalSettings reads retention and the clear boundary without counting events.
func (c *BootClient) JournalSettings(ctx context.Context) (boot.JournalState, error) {
	var v boot.JournalState
	err := localCall(ctx, c.http, "GET", "/journal/settings", nil, &v)
	return v, err
}

// SetJournalRetention sets automatic cleanup in days; 0 turns it off.
func (c *BootClient) SetJournalRetention(ctx context.Context, days int) error {
	body, err := json.Marshal(map[string]int{"days": days})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "PUT", "/journal/retention", body, nil)
}

// ClearJournal deletes the whole request log and returns how many requests
// it held.
func (c *BootClient) ClearJournal(ctx context.Context) (int64, error) {
	var v struct {
		Deleted int64 `json:"deleted"`
	}
	err := localCall(ctx, c.http, "POST", "/journal/clear", nil, &v)
	return v.Deleted, err
}

// ClearMachineEvents deletes boot_events belonging to a single machine key
// (and optional legacyMAC with empty machine_key) and returns the number of
// deleted rows.
func (c *BootClient) ClearMachineEvents(ctx context.Context, machineKey, legacyMAC string) (int64, error) {
	body, err := json.Marshal(struct {
		MachineKey string `json:"machine_key"`
		LegacyMAC  string `json:"legacy_mac,omitempty"`
	}{
		MachineKey: machineKey,
		LegacyMAC:  legacyMAC,
	})
	if err != nil {
		return 0, err
	}
	var v struct {
		Deleted int64 `json:"deleted"`
	}
	err = localCall(ctx, c.http, http.MethodPost, "/events/clear-machine", body, &v)
	return v.Deleted, err
}

// PruneInstallReports removes all previous installation reports for a machine
// key while keeping the newest report intact.
func (c *BootClient) PruneInstallReports(ctx context.Context, machineKey string) (int64, int64, error) {
	body, err := json.Marshal(struct {
		MachineKey string `json:"machine_key"`
	}{
		MachineKey: machineKey,
	})
	if err != nil {
		return 0, 0, err
	}
	var v struct {
		Deleted int64 `json:"deleted"`
		KeptID  int64 `json:"kept_id"`
	}
	err = localCall(ctx, c.http, http.MethodPost, "/install-reports/prune", body, &v)
	return v.Deleted, v.KeptID, err
}

// ClearSMBSessions forgets finished WinPE share sessions.
func (c *AgentClient) ClearSMBSessions(ctx context.Context) error {
	return localCall(ctx, c.http, "POST", "/smb-sessions/clear", nil, nil)
}

// DisconnectSMBSession asks the Agent to close an active client connection on the install share.
func (c *AgentClient) DisconnectSMBSession(ctx context.Context, id, ip, pid string) error {
	body, err := json.Marshal(map[string]string{"id": id, "ip": ip, "pid": pid})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, "POST", "/smb-sessions/disconnect", body, nil)
}

// CancelTransfer asks Boot to abort an in-flight HTTP file transfer.
func (c *BootClient) CancelTransfer(ctx context.Context, id int) error {
	return localCall(ctx, c.http, "POST", fmt.Sprintf("/transfers/%d/cancel", id), nil, nil)
}

// SetMaintenance pushes the current maintenance pause state to omb-boot.
func (c *BootClient) SetMaintenance(ctx context.Context, state boot.MaintenanceState) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/maintenance", body, nil)
}

// SetAccess pushes the allowed client subnet policy to omb-boot.
func (c *BootClient) SetAccess(ctx context.Context, policy boot.ClientAccessPolicy) error {
	body, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/access", body, nil)
}

// SetAfterInstallPolicy pushes global + per-installation after-install policy to omb-boot.
func (c *BootClient) SetAfterInstallPolicy(ctx context.Context, policy boot.AfterInstallPolicy) error {
	body, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/after-install/policy", body, nil)
}

// SetOSDriversPolicy pushes the OS driver packs and per-installation bindings to omb-boot.
func (c *BootClient) SetOSDriversPolicy(ctx context.Context, policy boot.OSDriversPolicy) error {
	body, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/os-drivers/policy", body, nil)
}

// OSDriverStats fetches cumulative OS driver pack application statistics from omb-boot.
func (c *BootClient) OSDriverStats(ctx context.Context) ([]boot.OSDriverPackStats, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/os-drivers/stats", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /os-drivers/stats: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var list []boot.OSDriverPackStats
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

// AnswerScriptStats fetches cumulative installation script application statistics from omb-boot.
func (c *BootClient) AnswerScriptStats(ctx context.Context) ([]boot.AnswerScriptStats, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/answers/stats", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /answers/stats: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var list []boot.AnswerScriptStats
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

// SetSoftwarePolicy pushes the post-install software packages and per-installation bindings to omb-boot.
func (c *BootClient) SetSoftwarePolicy(ctx context.Context, policy boot.SoftwarePolicy) error {
	body, err := json.Marshal(policy)
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/software/policy", body, nil)
}

// LocalBootMarks returns all MAC local-boot marks currently held by omb-boot.
func (c *BootClient) LocalBootMarks(ctx context.Context) ([]boot.LocalBootMark, error) {
	var marks []boot.LocalBootMark
	err := localCall(ctx, c.http, http.MethodGet, "/after-install/marks", nil, &marks)
	return marks, err
}

// SetLocalBootMark manually marks a machine (by machine_key) to boot from local disk.
func (c *BootClient) SetLocalBootMark(ctx context.Context, machineKey, mac, setBy string) error {
	body, err := json.Marshal(map[string]string{
		"mac":    mac,
		"source": boot.LocalBootSourceManual,
		"set_by": setBy,
	})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPut, "/after-install/marks?key="+url.QueryEscape(machineKey), body, nil)
}

// ClearLocalBootMark removes a machine's local-boot mark so it sees the menu again.
func (c *BootClient) ClearLocalBootMark(ctx context.Context, machineKey string) error {
	return localCall(ctx, c.http, http.MethodDelete, "/after-install/marks?key="+url.QueryEscape(machineKey), nil, nil)
}

// LatestInstallReport fetches the latest structured installation report for a
// machine key from omb-boot. Returns (nil, nil) when no report is stored yet.
func (c *BootClient) LatestInstallReport(ctx context.Context, machineKey string) (*boot.InstallReportRecord, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/install-reports/latest?key="+url.QueryEscape(machineKey), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /install-reports: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var rec boot.InstallReportRecord
	if err := json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListInstallReports fetches the saved installation report summaries (newest first)
// for a machine key from omb-boot.
func (c *BootClient) ListInstallReports(ctx context.Context, machineKey string) ([]boot.InstallReportSummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/install-reports/list?key="+url.QueryEscape(machineKey), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /install-reports/list: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var list []boot.InstallReportSummary
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

// InstallReportByID fetches one saved structured installation report by machine key and ID
// from omb-boot. Returns (nil, nil) when not found.
func (c *BootClient) InstallReportByID(ctx context.Context, machineKey string, id int64) (*boot.InstallReportRecord, error) {
	if id <= 0 {
		return nil, nil
	}
	q := url.Values{}
	q.Set("key", machineKey)
	q.Set("id", strconv.FormatInt(id, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/install-reports/item?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /install-reports/item: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var rec boot.InstallReportRecord
	if err := json.NewDecoder(io.LimitReader(res.Body, 256<<10)).Decode(&rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// LatestHardware fetches the latest hardware configuration snapshots per MAC
// from omb-boot install_reports.
func (c *BootClient) LatestHardware(ctx context.Context) ([]boot.InstallReportHardwareSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/install-reports/hardware", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /install-reports/hardware: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var list []boot.InstallReportHardwareSnapshot
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

// LatestReportSummaries fetches per-MAC summaries of the latest installation
// reports from omb-boot (hardware snapshot, PnP problems, and setuperr counts).
func (c *BootClient) LatestReportSummaries(ctx context.Context) ([]boot.InstallReportMachineSummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/install-reports/summary", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return nil, fmt.Errorf("local API /install-reports/summary: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	var list []boot.InstallReportMachineSummary
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&list); err != nil {
		return nil, err
	}
	return list, nil
}

func (c *BootClient) UbuntuSource(ctx context.Context) (autoinstall.SourceCatalog, error) {
	var catalog autoinstall.SourceCatalog
	err := localCall(ctx, c.http, http.MethodGet, "/ubuntu/source", nil, &catalog)
	return catalog, err
}

// UbuntuSourceFor verifies and reads the catalog of one immutable ISO source.
func (c *BootClient) UbuntuSourceFor(ctx context.Context, id int64, digest string) (autoinstall.SourceCatalog, error) {
	if id <= 0 || !ubuntuSourceDigest.MatchString(digest) {
		return autoinstall.SourceCatalog{}, fmt.Errorf("invalid Ubuntu source identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Minute}
	var catalog autoinstall.SourceCatalog
	endpoint := "/ubuntu/sources/" + strconv.FormatInt(id, 10) + "/" + digest
	if err := localCall(ctx, client, http.MethodGet, endpoint, nil, &catalog); err != nil {
		return autoinstall.SourceCatalog{}, err
	}
	if catalog.ISOSHA256 != digest {
		return autoinstall.SourceCatalog{}, fmt.Errorf("Ubuntu source digest mismatch")
	}
	return catalog, nil
}

func (c *BootClient) UbuntuLegacySource(ctx context.Context) (int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Minute}
	var source struct {
		ID     int64  `json:"id"`
		SHA256 string `json:"sha256"`
	}
	if err := localCall(ctx, client, http.MethodGet, "/ubuntu/legacy", nil, &source); err != nil {
		return 0, "", err
	}
	if source.ID <= 0 || !ubuntuSourceDigest.MatchString(source.SHA256) {
		return 0, "", fmt.Errorf("invalid legacy Ubuntu source identity")
	}
	return source.ID, source.SHA256, nil
}

func (c *BootClient) UbuntuISOPath(ctx context.Context) (string, error) {
	var location struct {
		Path string `json:"path"`
	}
	err := localCall(ctx, c.http, http.MethodGet, "/ubuntu/location", nil, &location)
	return location.Path, err
}

func (c *AgentClient) SetBootDrivers(ctx context.Context, rules []network.BootDriverRule) error {
	if rules == nil {
		rules = []network.BootDriverRule{}
	}
	payload, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return localCall(ctx, c.http, http.MethodPut, "/network/boot-drivers", payload, nil)
}

func (c *AgentClient) DiskUsage(ctx context.Context) (agent.DiskUsageReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 3 * time.Second}
	var report agent.DiskUsageReport
	err := localCall(ctx, client, http.MethodGet, "/disk-usage", nil, &report)
	return report, err
}

func (c *AgentClient) RemoveDriverPackage(ctx context.Context, hash string) error {
	body, err := json.Marshal(map[string]string{"sha256": hash})
	if err != nil {
		return err
	}
	return localCall(ctx, c.http, http.MethodPost, "/winpe-drivers/remove-package", body, nil)
}

func (c *AgentClient) SystemTime(ctx context.Context) (agent.SystemTimeState, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 5 * time.Second}
	var state agent.SystemTimeState
	err := localCall(ctx, client, http.MethodGet, "/system/time", nil, &state)
	return state, err
}

func (c *AgentClient) SetSystemTime(ctx context.Context, req agent.SystemTimeUpdate) (agent.SystemTimeState, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return agent.SystemTimeState{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Second}
	var state agent.SystemTimeState
	err = localCall(ctx, client, http.MethodPost, "/system/time", body, &state)
	return state, err
}

type LocalSMBAPI interface {
	ApplyLocalSMB(context.Context, agent.LocalSMBConfig) error
	SetLocalSMBPassword(context.Context, agent.LocalSMBPasswordRequest) error
}

var _ LocalSMBAPI = (*AgentClient)(nil)

func (c *AgentClient) ApplyLocalSMB(ctx context.Context, cfg agent.LocalSMBConfig) error {
	body, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 30 * time.Second}
	return localCall(ctx, client, http.MethodPut, "/local-smb/config", body, nil)
}

func (c *AgentClient) SetLocalSMBPassword(ctx context.Context, req agent.LocalSMBPasswordRequest) error {
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Second}
	return localCall(ctx, client, http.MethodPost, "/local-smb/password", body, nil)
}

func (c *AgentClient) ControlPort(ctx context.Context) (agent.ControlPortState, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 10 * time.Second}
	var state agent.ControlPortState
	err := localCall(ctx, client, http.MethodGet, "/control-port", nil, &state)
	return state, err
}

func (c *AgentClient) SetControlPort(ctx context.Context, port int) (agent.ControlPortApplyResult, error) {
	body, err := json.Marshal(agent.ControlPortRequest{Port: port})
	if err != nil {
		return agent.ControlPortApplyResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Second}
	var res agent.ControlPortApplyResult
	err = localCall(ctx, client, http.MethodPut, "/control-port", body, &res)
	return res, err
}

// OSDriverAPI is the Agent interface for managing target-OS driver packs in /var/lib/omb/os-drivers.
type OSDriverAPI interface {
	ScanOSDrivers(ctx context.Context) ([]agent.OSDriverPackScan, error)
	CreateOSDriverPack(ctx context.Context, slug string) (agent.OSDriverPackScan, error)
	ImportOSDrivers(ctx context.Context, slug, contentType string, body io.Reader) (agent.OSDriverPackScan, error)
	InspectOSDriverPack(ctx context.Context, slug string) (agent.OSDriverPackContents, error)
	AddOSDriverEntries(ctx context.Context, slug, parent, subdir, contentType string, body io.Reader) (agent.OSDriverPackScan, error)
	CreateOSDriverFolder(ctx context.Context, slug, name string) (agent.OSDriverPackScan, error)
	RenameOSDriverEntry(ctx context.Context, slug, oldName, newName string) (agent.OSDriverPackScan, error)
	DeleteOSDriverEntries(ctx context.Context, slug string, names []string) (agent.OSDriverPackScan, error)
	DeleteOSDriverINFs(ctx context.Context, slug string, infPaths []string) (agent.OSDriverINFDeleteResult, error)
	MoveOSDriverINFs(ctx context.Context, slug string, infPaths []string, targetDir string) (agent.OSDriverINFMoveResult, error)
	DeleteOSDriverPack(ctx context.Context, slug string) error
	ExportOSDrivers(ctx context.Context, items []agent.OSDriverExportItem) (io.ReadCloser, error)
}

var _ OSDriverAPI = (*AgentClient)(nil)

func (c *AgentClient) ScanOSDrivers(ctx context.Context) ([]agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	var res struct {
		Packs []agent.OSDriverPackScan `json:"packs"`
	}
	if err := localCallWithLimit(ctx, client, http.MethodGet, "/os-drivers/scan", nil, &res, osDriversScanResponseLimit); err != nil {
		return nil, err
	}
	return res.Packs, nil
}

type osDriverHTTPStatusError struct {
	status  int
	message string
}

func (e *osDriverHTTPStatusError) Error() string {
	if e.message != "" {
		return e.message
	}
	return fmt.Sprintf("agent returned HTTP %d", e.status)
}

func (c *AgentClient) CreateOSDriverPack(ctx context.Context, slug string) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]string{"slug": slug})
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	var scan agent.OSDriverPackScan
	if err := localCall(ctx, client, http.MethodPost, "/os-drivers/create", body, &scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) ImportOSDrivers(ctx context.Context, slug, contentType string, body io.Reader) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Hour}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://local/os-drivers/import?slug="+url.QueryEscape(slug), body)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return agent.OSDriverPackScan{}, &osDriverHTTPStatusError{status: resp.StatusCode, message: strings.TrimSpace(string(msg))}
	}
	var scan agent.OSDriverPackScan
	if err := json.NewDecoder(resp.Body).Decode(&scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) InspectOSDriverPack(ctx context.Context, slug string) (agent.OSDriverPackContents, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	var res agent.OSDriverPackContents
	if err := localCallWithLimit(ctx, client, http.MethodGet, "/os-drivers/"+url.PathEscape(slug)+"/contents", nil, &res, osDriverPackContentsResponseLimit); err != nil {
		return agent.OSDriverPackContents{}, err
	}
	return res, nil
}

func (c *AgentClient) AddOSDriverEntries(ctx context.Context, slug, parent, subdir, contentType string, body io.Reader) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Hour)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Hour}
	q := url.Values{}
	if parent = strings.TrimSpace(parent); parent != "" {
		q.Set("parent", parent)
	}
	if subdir = strings.TrimSpace(subdir); subdir != "" {
		q.Set("subdir", subdir)
	}
	endpoint := "http://local/os-drivers/" + url.PathEscape(slug) + "/add?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return agent.OSDriverPackScan{}, &osDriverHTTPStatusError{status: resp.StatusCode, message: strings.TrimSpace(string(msg))}
	}
	var scan agent.OSDriverPackScan
	if err := json.NewDecoder(resp.Body).Decode(&scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) CreateOSDriverFolder(ctx context.Context, slug, name string) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://local/os-drivers/"+url.PathEscape(slug)+"/create-folder", bytes.NewReader(body))
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return agent.OSDriverPackScan{}, &osDriverHTTPStatusError{status: resp.StatusCode, message: strings.TrimSpace(string(msg))}
	}
	var scan agent.OSDriverPackScan
	if err := json.NewDecoder(resp.Body).Decode(&scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) RenameOSDriverEntry(ctx context.Context, slug, oldName, newName string) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]string{
		"old_name": oldName,
		"new_name": newName,
	})
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://local/os-drivers/"+url.PathEscape(slug)+"/rename-entry", bytes.NewReader(body))
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return agent.OSDriverPackScan{}, &osDriverHTTPStatusError{status: resp.StatusCode, message: strings.TrimSpace(string(msg))}
	}
	var scan agent.OSDriverPackScan
	if err := json.NewDecoder(resp.Body).Decode(&scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) DeleteOSDriverEntries(ctx context.Context, slug string, names []string) (agent.OSDriverPackScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]any{"names": names})
	if err != nil {
		return agent.OSDriverPackScan{}, err
	}
	var scan agent.OSDriverPackScan
	if err := localCall(ctx, client, http.MethodPost, "/os-drivers/"+url.PathEscape(slug)+"/delete-entries", body, &scan); err != nil {
		return agent.OSDriverPackScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) DeleteOSDriverINFs(ctx context.Context, slug string, infPaths []string) (agent.OSDriverINFDeleteResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]any{"paths": infPaths})
	if err != nil {
		return agent.OSDriverINFDeleteResult{}, err
	}
	var res agent.OSDriverINFDeleteResult
	if err := localCall(ctx, client, http.MethodPost, "/os-drivers/"+url.PathEscape(slug)+"/delete-infs", body, &res); err != nil {
		return agent.OSDriverINFDeleteResult{}, err
	}
	return res, nil
}

func (c *AgentClient) MoveOSDriverINFs(ctx context.Context, slug string, infPaths []string, targetDir string) (agent.OSDriverINFMoveResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	body, err := json.Marshal(map[string]any{"paths": infPaths, "target_dir": targetDir})
	if err != nil {
		return agent.OSDriverINFMoveResult{}, err
	}
	var res agent.OSDriverINFMoveResult
	if err := localCall(ctx, client, http.MethodPost, "/os-drivers/"+url.PathEscape(slug)+"/move-infs", body, &res); err != nil {
		return agent.OSDriverINFMoveResult{}, err
	}
	return res, nil
}

func (c *AgentClient) DeleteOSDriverPack(ctx context.Context, slug string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	return localCall(ctx, client, http.MethodDelete, "/os-drivers/"+url.PathEscape(slug), nil, nil)
}

func (c *AgentClient) ExportOSDrivers(ctx context.Context, items []agent.OSDriverExportItem) (io.ReadCloser, error) {
	body, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/os-drivers/export", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: c.http.Transport}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound {
		_ = res.Body.Close()
		return nil, os.ErrNotExist
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		_ = res.Body.Close()
		return nil, fmt.Errorf("OS driver export: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return res.Body, nil
}

// SoftwareAPI is the Agent interface for managing post-install software packages in /var/lib/omb/software.
type SoftwareAPI interface {
	ScanAllSoftware(ctx context.Context) ([]agent.SoftwarePackageScan, error)
	ScanSoftwarePackage(ctx context.Context, slug string) (agent.SoftwarePackageScan, error)
	EnsureSoftwarePackageDir(ctx context.Context, slug string) error
	UploadSoftwareFiles(ctx context.Context, slug string, unpackZIP bool, contentType string, body io.Reader) (agent.SoftwarePackageScan, error)
	DeleteSoftwareEntry(ctx context.Context, slug, relPath string) (agent.SoftwarePackageScan, error)
	DeleteSoftwarePackage(ctx context.Context, slug string) error
	ExportSoftwarePackage(ctx context.Context, slug string) (io.ReadCloser, error)
}

var _ SoftwareAPI = (*AgentClient)(nil)

func (c *AgentClient) ScanAllSoftware(ctx context.Context) ([]agent.SoftwarePackageScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 5 * time.Minute}
	var scans []agent.SoftwarePackageScan
	if err := localCall(ctx, client, http.MethodGet, "/software/scan", nil, &scans); err != nil {
		return nil, err
	}
	return scans, nil
}

func (c *AgentClient) ScanSoftwarePackage(ctx context.Context, slug string) (agent.SoftwarePackageScan, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 5 * time.Minute}
	var scan agent.SoftwarePackageScan
	if err := localCall(ctx, client, http.MethodGet, "/software/"+url.PathEscape(slug)+"/scan", nil, &scan); err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) EnsureSoftwarePackageDir(ctx context.Context, slug string) error {
	return localCall(ctx, c.http, http.MethodPost, "/software/"+url.PathEscape(slug)+"/ensure", nil, nil)
}

func (c *AgentClient) UploadSoftwareFiles(ctx context.Context, slug string, unpackZIP bool, contentType string, body io.Reader) (agent.SoftwarePackageScan, error) {
	u := "http://unix/software/" + url.PathEscape(slug) + "/upload"
	if unpackZIP {
		u += "?unpack_zip=1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, body)
	if err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	req.Header.Set("Content-Type", contentType)
	client := &http.Client{Transport: c.http.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return agent.SoftwarePackageScan{}, fmt.Errorf("software upload: %d %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var scan agent.SoftwarePackageScan
	if err := json.NewDecoder(resp.Body).Decode(&scan); err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) DeleteSoftwareEntry(ctx context.Context, slug, relPath string) (agent.SoftwarePackageScan, error) {
	var scan agent.SoftwarePackageScan
	u := "/software/" + url.PathEscape(slug) + "/entry?path=" + url.QueryEscape(relPath)
	if err := localCall(ctx, c.http, http.MethodDelete, u, nil, &scan); err != nil {
		return agent.SoftwarePackageScan{}, err
	}
	return scan, nil
}

func (c *AgentClient) DeleteSoftwarePackage(ctx context.Context, slug string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	return localCall(ctx, client, http.MethodDelete, "/software/"+url.PathEscape(slug), nil, nil)
}

func (c *AgentClient) ExportSoftwarePackage(ctx context.Context, slug string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/software/"+url.PathEscape(slug)+"/export", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: c.http.Transport}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusNotFound {
		_ = res.Body.Close()
		return nil, os.ErrNotExist
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		_ = res.Body.Close()
		return nil, fmt.Errorf("software export: %d %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	return res.Body, nil
}

// SecureBootAgentAPI is the Agent interface for custom Secure Boot signing and verification.
type SecureBootAgentAPI interface {
	SecureBootStatus(ctx context.Context) (agent.SecureBootAgentStatus, error)
	ApplySecureBoot(ctx context.Context, certDER []byte, ownerGUID, subject string, keyPKCS8 []byte) (agent.SecureBootAgentStatus, error)
	RestoreSecureBoot(ctx context.Context) (agent.SecureBootAgentStatus, error)
	SignEFIWithAgent(ctx context.Context, peBytes, certDER, keyPKCS8 []byte) ([]byte, []secureboot.PESignatureInfo, error)
}

var _ SecureBootAgentAPI = (*AgentClient)(nil)

func (c *AgentClient) SecureBootStatus(ctx context.Context) (agent.SecureBootAgentStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 15 * time.Second}
	var status agent.SecureBootAgentStatus
	err := localCall(ctx, client, http.MethodGet, "/secure-boot/status", nil, &status)
	return status, err
}

func (c *AgentClient) ApplySecureBoot(ctx context.Context, certDER []byte, ownerGUID, subject string, keyPKCS8 []byte) (agent.SecureBootAgentStatus, error) {
	body, err := json.Marshal(struct {
		CertDER   []byte `json:"cert_der"`
		OwnerGUID string `json:"owner_guid"`
		Subject   string `json:"subject"`
		KeyPKCS8  []byte `json:"key_pkcs8"`
	}{
		CertDER:   certDER,
		OwnerGUID: ownerGUID,
		Subject:   subject,
		KeyPKCS8:  keyPKCS8,
	})
	if err != nil {
		return agent.SecureBootAgentStatus{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	var status agent.SecureBootAgentStatus
	err = localCall(ctx, client, http.MethodPost, "/secure-boot/apply", body, &status)
	return status, err
}

func (c *AgentClient) RestoreSecureBoot(ctx context.Context) (agent.SecureBootAgentStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	var status agent.SecureBootAgentStatus
	err := localCall(ctx, client, http.MethodPost, "/secure-boot/restore", nil, &status)
	return status, err
}

func (c *AgentClient) SignEFIWithAgent(ctx context.Context, peBytes, certDER, keyPKCS8 []byte) ([]byte, []secureboot.PESignatureInfo, error) {
	body, err := json.Marshal(struct {
		PEBase64 []byte `json:"pe_base64"`
		CertDER  []byte `json:"cert_der"`
		KeyPKCS8 []byte `json:"key_pkcs8"`
	}{
		PEBase64: peBytes,
		CertDER:  certDER,
		KeyPKCS8: keyPKCS8,
	})
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	client := &http.Client{Transport: c.http.Transport, Timeout: 2 * time.Minute}
	var res struct {
		PEBase64   []byte                       `json:"pe_base64"`
		Signatures []secureboot.PESignatureInfo `json:"signatures"`
	}
	if err := localCall(ctx, client, http.MethodPost, "/secure-boot/sign-file", body, &res); err != nil {
		return nil, nil, err
	}
	return res.PEBase64, res.Signatures, nil
}
