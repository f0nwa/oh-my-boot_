package control

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ResourceEdit records the actor and timestamp of the most recent edit to a
// library resource as reconstructed from audit_events.
type ResourceEdit struct {
	Actor string
	At    time.Time
}

// ResourceAuthors resolves the original actor recorded when a library resource
// was created or uploaded, plus the most recent editor and timestamp for
// editable installation scripts. The first successful event owns a
// content-addressed resource, even when the same file is uploaded again later.
type ResourceAuthors struct {
	Installations         map[int64]string
	InstallationCreatedAt map[int64]time.Time
	InstallationEdited    map[int64]ResourceEdit
	Answers               map[int64]string
	AnswerEdited          map[int64]ResourceEdit
	UbuntuAnswers         map[int64]string
	UbuntuAnswerEdited    map[int64]ResourceEdit
	Images                map[string]string
	ImageUploadedAt       map[string]time.Time
	Drivers               map[string]string
	DriverPackageEdited   map[string]ResourceEdit
	DriverConfigs         map[int64]string
	OSDriverPackEdited    map[int64]ResourceEdit
}

func (a ResourceAuthors) clone() ResourceAuthors {
	out := ResourceAuthors{
		Installations:         make(map[int64]string, len(a.Installations)),
		InstallationCreatedAt: make(map[int64]time.Time, len(a.InstallationCreatedAt)),
		InstallationEdited:    make(map[int64]ResourceEdit, len(a.InstallationEdited)),
		Answers:               make(map[int64]string, len(a.Answers)),
		AnswerEdited:          make(map[int64]ResourceEdit, len(a.AnswerEdited)),
		UbuntuAnswers:         make(map[int64]string, len(a.UbuntuAnswers)),
		UbuntuAnswerEdited:    make(map[int64]ResourceEdit, len(a.UbuntuAnswerEdited)),
		Images:                make(map[string]string, len(a.Images)),
		ImageUploadedAt:       make(map[string]time.Time, len(a.ImageUploadedAt)),
		Drivers:               make(map[string]string, len(a.Drivers)),
		DriverPackageEdited:   make(map[string]ResourceEdit, len(a.DriverPackageEdited)),
		DriverConfigs:         make(map[int64]string, len(a.DriverConfigs)),
		OSDriverPackEdited:    make(map[int64]ResourceEdit, len(a.OSDriverPackEdited)),
	}
	for k, v := range a.Installations {
		out.Installations[k] = v
	}
	for k, v := range a.InstallationCreatedAt {
		out.InstallationCreatedAt[k] = v
	}
	for k, v := range a.InstallationEdited {
		out.InstallationEdited[k] = v
	}
	for k, v := range a.Answers {
		out.Answers[k] = v
	}
	for k, v := range a.AnswerEdited {
		out.AnswerEdited[k] = v
	}
	for k, v := range a.UbuntuAnswers {
		out.UbuntuAnswers[k] = v
	}
	for k, v := range a.UbuntuAnswerEdited {
		out.UbuntuAnswerEdited[k] = v
	}
	for k, v := range a.Images {
		out.Images[k] = v
	}
	for k, v := range a.ImageUploadedAt {
		out.ImageUploadedAt[k] = v
	}
	for k, v := range a.Drivers {
		out.Drivers[k] = v
	}
	for k, v := range a.DriverPackageEdited {
		out.DriverPackageEdited[k] = v
	}
	for k, v := range a.DriverConfigs {
		out.DriverConfigs[k] = v
	}
	for k, v := range a.OSDriverPackEdited {
		out.OSDriverPackEdited[k] = v
	}
	return out
}

type resourceAuthorsCache struct {
	mu      sync.RWMutex
	data    ResourceAuthors
	expires time.Time
	valid   bool
}

var defaultResourceAuthorsCache resourceAuthorsCache

const resourceAuthorsTTL = 60 * time.Second

func (c *resourceAuthorsCache) get(now time.Time) (ResourceAuthors, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.valid && now.Before(c.expires) {
		return c.data.clone(), true
	}
	return ResourceAuthors{}, false
}

func (c *resourceAuthorsCache) set(authors ResourceAuthors, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = authors.clone()
	c.expires = now.Add(resourceAuthorsTTL)
	c.valid = true
}

func (c *resourceAuthorsCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.valid = false
	c.data = ResourceAuthors{}
	c.expires = time.Time{}
}

// InvalidateResourceAuthorsCache clears the cached ResourceAuthors on the server.
func (s *Server) InvalidateResourceAuthorsCache() {
	if s != nil {
		s.authorsCache.invalidate()
	}
	defaultResourceAuthorsCache.invalidate()
}

// InvalidateResourceAuthorsCache invalidates the global default ResourceAuthors cache.
func InvalidateResourceAuthorsCache() {
	defaultResourceAuthorsCache.invalidate()
}

func (s *Server) resourceAuthors(ctx context.Context) ResourceAuthors {
	if s == nil {
		return ResourceAuthors{}
	}
	now := time.Now()
	if cached, ok := s.authorsCache.get(now); ok {
		return cached
	}

	store, ok := s.Store.(interface {
		ResourceAuthors(context.Context) (ResourceAuthors, error)
	})
	if !ok {
		return ResourceAuthors{}
	}
	authors, err := store.ResourceAuthors(ctx)
	if err != nil {
		return ResourceAuthors{}
	}
	s.authorsCache.set(authors, now)
	return authors.clone()
}

func imageAuthorKey(storageID int64, path string) string {
	return fmt.Sprintf("%d:%s", storageID, path)
}

func parseAuditResourceID(detail string) (int64, bool) {
	if id, err := strconv.ParseInt(strings.TrimSpace(detail), 10, 64); err == nil && id > 0 {
		return id, true
	}
	for _, field := range strings.Fields(detail) {
		if strings.HasPrefix(field, "id=") {
			id, err := strconv.ParseInt(strings.TrimPrefix(field, "id="), 10, 64)
			if err == nil && id > 0 {
				return id, true
			}
			return 0, false
		}
	}
	return 0, false
}

func applyResourceAuthorEvent(authors *ResourceAuthors, action, detail, actor string, at time.Time) {
	switch action {
	case "windows-answer.update", "windows-answer.metadata":
		if id, ok := parseAuditResourceID(detail); ok {
			if authors.AnswerEdited == nil {
				authors.AnswerEdited = map[int64]ResourceEdit{}
			}
			authors.AnswerEdited[id] = ResourceEdit{Actor: actor, At: at}
		}
		return
	case "ubuntu-autoinstall.update", "ubuntu-autoinstall.metadata":
		if id, ok := parseAuditResourceID(detail); ok {
			if authors.UbuntuAnswerEdited == nil {
				authors.UbuntuAnswerEdited = map[int64]ResourceEdit{}
			}
			authors.UbuntuAnswerEdited[id] = ResourceEdit{Actor: actor, At: at}
		}
		return
	case "os_drivers.update", "os_drivers.add_items", "os_drivers.rename_item", "os_drivers.delete_items", "os_drivers.delete_infs", "os_drivers.move_infs", "os_drivers.create_folder", "os_drivers.toggle_pack", "os_drivers.toggle_item":
		if id, ok := parseAuditResourceID(detail); ok {
			if authors.OSDriverPackEdited == nil {
				authors.OSDriverPackEdited = map[int64]ResourceEdit{}
			}
			authors.OSDriverPackEdited[id] = ResourceEdit{Actor: actor, At: at}
		}
		return
	case "os_drivers.toggle_batch":
		for _, field := range strings.Fields(detail) {
			if !strings.HasPrefix(field, "ids=") {
				continue
			}
			for _, rawID := range strings.Split(strings.TrimPrefix(field, "ids="), ",") {
				id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
				if err != nil || id <= 0 {
					continue
				}
				if authors.OSDriverPackEdited == nil {
					authors.OSDriverPackEdited = map[int64]ResourceEdit{}
				}
				authors.OSDriverPackEdited[id] = ResourceEdit{Actor: actor, At: at}
			}
			break
		}
		return
	case "driver-package.update":
		for _, field := range strings.Fields(detail) {
			if strings.HasPrefix(field, "sha256=") {
				sha := strings.TrimPrefix(field, "sha256=")
				if sha != "" {
					if authors.DriverPackageEdited == nil {
						authors.DriverPackageEdited = map[string]ResourceEdit{}
					}
					authors.DriverPackageEdited[sha] = ResourceEdit{Actor: actor, At: at}
				}
				break
			}
		}
		return
	case "installation.update":
		id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(detail), "install_"), 10, 64)
		if err == nil && id > 0 {
			if authors.InstallationEdited == nil {
				authors.InstallationEdited = map[int64]ResourceEdit{}
			}
			authors.InstallationEdited[id] = ResourceEdit{Actor: actor, At: at}
		}
		return
	}
	if actor == "" && action != "installation.create" && action != "iso.upload" && action != "iso.download_url" && action != "iso.migrate" {
		return
	}
	switch action {
	case "installation.create":
		id, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(detail), "install_"), 10, 64)
		if err == nil && id > 0 {
			if authors.InstallationCreatedAt == nil {
				authors.InstallationCreatedAt = map[int64]time.Time{}
			}
			if _, exists := authors.InstallationCreatedAt[id]; !exists {
				authors.InstallationCreatedAt[id] = at
			}
			if actor != "" && authors.Installations[id] == "" {
				authors.Installations[id] = actor
			}
		}
	case "windows-answer.create":
		if id, ok := parseAuditResourceID(detail); ok {
			authors.Answers[id] = actor
		}
	case "ubuntu-autoinstall.create", "ubuntu-autoinstall.upload":
		id, err := strconv.ParseInt(detail, 10, 64)
		if err == nil && id > 0 && authors.UbuntuAnswers[id] == "" {
			authors.UbuntuAnswers[id] = actor
		}
	case "iso.upload", "iso.download_url":
		firstSpace := strings.IndexByte(detail, ' ')
		lastSpace := strings.LastIndexByte(detail, ' ')
		if firstSpace <= 0 || lastSpace <= firstSpace {
			return
		}
		storageID, err := strconv.ParseInt(detail[:firstSpace], 10, 64)
		if err == nil && storageID > 0 {
			path := detail[firstSpace+1 : lastSpace]
			key := imageAuthorKey(storageID, path)
			if _, exists := authors.ImageUploadedAt[key]; !exists {
				authors.ImageUploadedAt[key] = at
			}
			if authors.Images[key] == "" {
				authors.Images[key] = actor
			}
		}
	case "iso.migrate":
		fields := strings.Fields(detail)
		if len(fields) >= 3 {
			srcID, err1 := strconv.ParseInt(fields[0], 10, 64)
			dstID, err2 := strconv.ParseInt(fields[1], 10, 64)
			if err1 == nil && err2 == nil && srcID > 0 && dstID > 0 {
				p := strings.Join(fields[2:], " ")
				oldKey := imageAuthorKey(srcID, p)
				newKey := imageAuthorKey(dstID, p)
				if origTime, ok := authors.ImageUploadedAt[oldKey]; ok {
					authors.ImageUploadedAt[newKey] = origTime
				} else {
					authors.ImageUploadedAt[newKey] = at
				}
				if origAuthor, ok := authors.Images[oldKey]; ok {
					authors.Images[newKey] = origAuthor
				} else if actor != "" {
					authors.Images[newKey] = actor
				}
			}
		}
	case "driver.import":
		fields := strings.Fields(detail)
		if len(fields) == 0 || strings.Contains(fields[0], "=") || len(fields) > 1 && fields[1] == "existing" {
			return
		}
		if authors.Drivers[fields[0]] == "" {
			authors.Drivers[fields[0]] = actor
		}
	case "driver-config.create":
		if id, ok := parseAuditResourceID(detail); ok && authors.DriverConfigs[id] == "" {
			authors.DriverConfigs[id] = actor
		}
	}
}

func (s Store) ResourceAuthors(ctx context.Context) (ResourceAuthors, error) {
	rows, err := s.Pool.Query(ctx, `SELECT a.action,a.detail,COALESCE(u.username,''),a.occurred_at
		FROM audit_events a LEFT JOIN users u ON u.id=a.actor_id
		WHERE a.result='ok' AND a.action IN ('installation.create','installation.update','windows-answer.create','windows-answer.update','windows-answer.metadata','ubuntu-autoinstall.create','ubuntu-autoinstall.upload','ubuntu-autoinstall.update','ubuntu-autoinstall.metadata','iso.upload','iso.download_url','iso.migrate','driver.import','driver-package.update','driver-config.create','os_drivers.update','os_drivers.add_items','os_drivers.rename_item','os_drivers.delete_items','os_drivers.delete_infs','os_drivers.move_infs','os_drivers.create_folder','os_drivers.toggle_pack','os_drivers.toggle_batch','os_drivers.toggle_item')
		ORDER BY a.id`)
	if err != nil {
		return ResourceAuthors{}, err
	}
	defer rows.Close()
	authors := ResourceAuthors{
		Installations: map[int64]string{}, InstallationCreatedAt: map[int64]time.Time{}, InstallationEdited: map[int64]ResourceEdit{},
		Answers: map[int64]string{}, AnswerEdited: map[int64]ResourceEdit{},
		UbuntuAnswers: map[int64]string{}, UbuntuAnswerEdited: map[int64]ResourceEdit{},
		Images: map[string]string{}, Drivers: map[string]string{}, DriverPackageEdited: map[string]ResourceEdit{},
		DriverConfigs: map[int64]string{}, ImageUploadedAt: map[string]time.Time{}, OSDriverPackEdited: map[int64]ResourceEdit{},
	}
	for rows.Next() {
		var action, detail, actor string
		var at time.Time
		if err := rows.Scan(&action, &detail, &actor, &at); err != nil {
			return ResourceAuthors{}, err
		}
		applyResourceAuthorEvent(&authors, action, detail, actor, at)
	}
	return authors, rows.Err()
}
