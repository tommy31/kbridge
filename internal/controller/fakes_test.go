package controller

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
)

// fakeS3 emulates the S3 bucket operations with the behaviours AWS documents, such as 404 NoSuchTagSet and Content-MD5 on tagging.
type fakeS3 struct {
	mu      sync.Mutex
	buckets map[string]*s3Bucket
	creates int
}

// s3Bucket is the stored state of one bucket.
type s3Bucket struct {
	region     string
	versioning string
	tags       map[string]string
}

type s3Versioning struct {
	XMLName xml.Name `xml:"VersioningConfiguration"`
	Status  string   `xml:"Status,omitempty"`
}

type s3Tag struct {
	Key   string `xml:"Key"`
	Value string `xml:"Value"`
}

type s3Tagging struct {
	XMLName xml.Name `xml:"Tagging"`
	Tags    []s3Tag  `xml:"TagSet>Tag"`
}

type s3Create struct {
	LocationConstraint string `xml:"LocationConstraint"`
}

// ServeHTTP routes virtual-hosted bucket requests.
func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKID/") {
		s3Error(w, http.StatusForbidden, "AccessDenied")
		return
	}
	labels := strings.Split(r.Host, ".")
	name, region := labels[0], labels[2]
	b := f.buckets[name]
	body, _ := io.ReadAll(r.Body)
	// The SigV4 signer rewrites "?versioning" as "?versioning="; S3 accepts both.
	switch q := strings.TrimSuffix(r.URL.RawQuery, "="); {
	case r.Method == http.MethodPut && q == "":
		f.create(w, name, region, body)
	case b == nil:
		s3Error(w, http.StatusNotFound, "NoSuchBucket")
	case r.Method == http.MethodHead && q == "":
		w.Header().Set("x-amz-bucket-region", b.region)
	case q == "versioning":
		f.versioning(w, r.Method, b, body)
	case q == "tagging":
		f.tagging(w, r, b, body)
	case r.Method == http.MethodDelete && q == "":
		delete(f.buckets, name)
		w.WriteHeader(http.StatusNoContent)
	default:
		s3Error(w, http.StatusBadRequest, "InvalidRequest")
	}
}

// create implements CreateBucket, including the us-east-1 location rule.
func (f *fakeS3) create(w http.ResponseWriter, name, region string, body []byte) {
	f.creates++
	if strings.HasPrefix(name, "kb-rejected") {
		s3Error(w, http.StatusBadRequest, "InvalidBucketName")
		return
	}
	if _, ok := f.buckets[name]; ok {
		s3Error(w, http.StatusConflict, "BucketAlreadyOwnedByYou")
		return
	}
	var c s3Create
	if len(body) > 0 && xml.Unmarshal(body, &c) != nil {
		s3Error(w, http.StatusBadRequest, "MalformedXML")
		return
	}
	if (len(body) == 0 && region != "us-east-1") || (len(body) > 0 && c.LocationConstraint != region) {
		s3Error(w, http.StatusBadRequest, "IllegalLocationConstraintException")
		return
	}
	f.buckets[name] = &s3Bucket{region: region, tags: map[string]string{}}
}

// versioning implements GetBucketVersioning and PutBucketVersioning.
func (f *fakeS3) versioning(w http.ResponseWriter, method string, b *s3Bucket, body []byte) {
	if method != http.MethodPut {
		writeXML(w, s3Versioning{Status: b.versioning})
		return
	}
	var v s3Versioning
	if xml.Unmarshal(body, &v) != nil {
		s3Error(w, http.StatusBadRequest, "MalformedXML")
		return
	}
	b.versioning = v.Status
}

// tagging implements GetBucketTagging, PutBucketTagging and DeleteBucketTagging.
func (f *fakeS3) tagging(w http.ResponseWriter, r *http.Request, b *s3Bucket, body []byte) {
	switch r.Method {
	case http.MethodGet:
		if len(b.tags) == 0 {
			s3Error(w, http.StatusNotFound, "NoSuchTagSet")
			return
		}
		var t s3Tagging
		for _, k := range slices.Sorted(maps.Keys(b.tags)) {
			t.Tags = append(t.Tags, s3Tag{Key: k, Value: b.tags[k]})
		}
		writeXML(w, t)
	case http.MethodPut:
		var t s3Tagging
		if r.Header.Get("Content-MD5") == "" || xml.Unmarshal(body, &t) != nil {
			s3Error(w, http.StatusBadRequest, "InvalidRequest")
			return
		}
		b.tags = map[string]string{}
		for _, tag := range t.Tags {
			b.tags[tag.Key] = tag.Value
		}
	case http.MethodDelete:
		b.tags = map[string]string{}
		w.WriteHeader(http.StatusNoContent)
	}
}

// bucket returns a copy of a stored bucket.
func (f *fakeS3) bucket(name string) (s3Bucket, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.buckets[name]
	if !ok {
		return s3Bucket{}, false
	}
	return s3Bucket{region: b.region, versioning: b.versioning, tags: maps.Clone(b.tags)}, true
}

// mutate changes a stored bucket as an out-of-band actor would.
func (f *fakeS3) mutate(name string, change func(*s3Bucket)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b, ok := f.buckets[name]; ok {
		change(b)
	} else {
		b = &s3Bucket{tags: map[string]string{}}
		change(b)
		f.buckets[name] = b
	}
}

// createAttempts returns the number of CreateBucket requests received.
func (f *fakeS3) createAttempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates
}

// remove deletes a stored bucket out of band.
func (f *fakeS3) remove(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.buckets, name)
}

// s3Error writes an S3 XML error.
func s3Error(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", code, code)
}

// writeXML writes an XML document.
func writeXML(w http.ResponseWriter, v any) {
	out, _ := xml.Marshal(v)
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write(out)
}

// fakeR2 emulates the Cloudflare R2 bucket API, with buckets separated by jurisdiction.
type fakeR2 struct {
	mu      sync.Mutex
	buckets map[string]*r2Bucket
	// recreateBlocked holds the deleted buckets whose name Cloudflare blocks for about a minute.
	recreateBlocked map[string]bool
}

// r2Bucket is the API representation of one bucket.
type r2Bucket struct {
	Name         string `json:"name"`
	Location     string `json:"location"`
	Jurisdiction string `json:"jurisdiction"`
	StorageClass string `json:"storage_class"`
	CreationDate string `json:"creation_date"`
}

// ServeHTTP routes /client/v4/accounts/acc-1/r2/buckets requests.
func (f *fakeR2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	const prefix = "/client/v4/accounts/acc-1/r2/buckets"
	if r.Header.Get("Authorization") != "Bearer cf-token" {
		cfError(w, http.StatusForbidden, 10000, "Authentication error")
		return
	}
	if !strings.HasPrefix(r.URL.Path, prefix) {
		cfError(w, http.StatusNotFound, 7003, "Could not route to "+r.URL.Path)
		return
	}
	jurisdiction := r.Header.Get("cf-r2-jurisdiction")
	if jurisdiction == "" {
		jurisdiction = "default"
	}
	name := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/")
	b := f.buckets[jurisdiction+"/"+name]
	switch {
	case r.Method == http.MethodPost && name == "":
		f.create(w, r, jurisdiction)
	case b == nil:
		cfError(w, http.StatusNotFound, 10006, "The specified bucket does not exist.")
	case r.Method == http.MethodGet:
		cfResult(w, b)
	case r.Method == http.MethodPatch && r.Header.Get("cf-r2-storage-class") != "":
		b.StorageClass = r.Header.Get("cf-r2-storage-class")
		cfResult(w, b)
	case r.Method == http.MethodDelete:
		delete(f.buckets, jurisdiction+"/"+name)
		cfResult(w, map[string]any{})
	default:
		cfError(w, http.StatusBadRequest, 10040, "invalid request")
	}
}

// create implements Create Bucket.
func (f *fakeR2) create(w http.ResponseWriter, r *http.Request, jurisdiction string) {
	var in struct {
		Name         string `json:"name"`
		LocationHint string `json:"locationHint"`
		StorageClass string `json:"storageClass"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" {
		cfError(w, http.StatusBadRequest, 10040, "invalid body")
		return
	}
	key := jurisdiction + "/" + in.Name
	if f.recreateBlocked[key] {
		cfError(w, http.StatusConflict, 10073, "Bucket was deleted recently; same-name recreation is blocked for now")
		return
	}
	if _, ok := f.buckets[key]; ok {
		cfError(w, http.StatusConflict, 10004, "The bucket you tried to create already exists, and you own it.")
		return
	}
	b := &r2Bucket{Name: in.Name, Location: "enam", Jurisdiction: jurisdiction, StorageClass: "Standard", CreationDate: "2026-12-05T00:00:00Z"}
	if in.LocationHint != "" {
		b.Location = in.LocationHint
	}
	if in.StorageClass != "" {
		b.StorageClass = in.StorageClass
	}
	f.buckets[key] = b
	cfResult(w, b)
}

// deleteOutside deletes a bucket as someone outside kbridge would, and blocks the reuse of its name until unblock.
func (f *fakeR2) deleteOutside(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.buckets, key)
	f.recreateBlocked[key] = true
}

// unblock lets a bucket name keyed by jurisdiction/name be reused.
func (f *fakeR2) unblock(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.recreateBlocked, key)
}

// bucket returns a copy of a stored bucket keyed by jurisdiction/name.
func (f *fakeR2) bucket(key string) (r2Bucket, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.buckets[key]
	if !ok {
		return r2Bucket{}, false
	}
	return *b, true
}

// cfResult writes a Cloudflare success envelope.
func cfResult(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "messages": []any{}, "result": v})
}

// cfError writes a Cloudflare error envelope.
func cfError(w http.ResponseWriter, status, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false, "messages": []any{}, "errors": []any{map[string]any{"code": code, "message": message}},
	})
}

// fakeWidgets emulates an API that assigns identifiers on create.
type fakeWidgets struct {
	mu    sync.Mutex
	next  int
	posts int
	// loseCode is the status of the next create, which stores the widget before it answers; 0 answers normally.
	loseCode int
	// throttled counts the next creates that the API refuses with a 429 before it stores anything.
	throttled int
	widgets   map[string]*widget
	// theme is the one setting of the API, and failPuts makes the API answer a 502 to each change of it.
	theme    string
	failPuts bool
}

// widget is the API representation of one widget.
type widget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ServeHTTP routes /widgets requests.
func (f *fakeWidgets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/widgets/")
	switch {
	case r.URL.Path == "/settings/main":
		f.settings(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/widgets":
		f.create(w, r)
	case f.widgets[id] == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "not found"})
	case r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.widgets[id])
	case r.Method == http.MethodPatch:
		var in widget
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid body"})
			return
		}
		f.widgets[id].Size = in.Size
		writeJSON(w, http.StatusOK, f.widgets[id])
	case r.Method == http.MethodDelete:
		delete(f.widgets, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// settings reads or changes the one setting, which exists without being created.
func (f *fakeWidgets) settings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		if f.failPuts {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var in struct {
			Theme string `json:"theme"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid body"})
			return
		}
		f.theme = in.Theme
	}
	writeJSON(w, http.StatusOK, map[string]string{"theme": f.theme})
}

// failSettingsChanges makes each change of the setting fail with a 502, which leaves the setting as it is, or lets them through again.
func (f *fakeWidgets) failSettingsChanges(fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failPuts = fail
}

// resetSettings puts the setting back to the value of a new installation.
func (f *fakeWidgets) resetSettings() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.theme = "light"
}

// settingsTheme returns the setting.
func (f *fakeWidgets) settingsTheme() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.theme
}

// create stores a widget under a new identifier. A throttled create is refused with a 429 that asks for a retry
// after one second and stores nothing; with loseCode set, the widget is stored and the client gets that status.
func (f *fakeWidgets) create(w http.ResponseWriter, r *http.Request) {
	f.posts++
	if f.throttled > 0 {
		f.throttled--
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"message": "slow down"})
		return
	}
	var in widget
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Size > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "size must be at most 100"})
		return
	}
	f.next++
	in.ID = fmt.Sprintf("w-%d", f.next)
	f.widgets[in.ID] = &in
	if f.loseCode != 0 {
		w.WriteHeader(f.loseCode)
		f.loseCode = 0
		return
	}
	writeJSON(w, http.StatusCreated, in)
}

// loseNextResponse makes the next create succeed behind a 502.
func (f *fakeWidgets) loseNextResponse() {
	f.loseNextAs(http.StatusBadGateway)
}

// loseNextAs makes the next create succeed behind the given error status.
func (f *fakeWidgets) loseNextAs(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loseCode = status
}

// throttleCreates makes the next n creates answer 429.
func (f *fakeWidgets) throttleCreates(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.throttled = n
}

// stats returns the number of create requests and the stored widget identifiers.
func (f *fakeWidgets) stats() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posts, slices.Sorted(maps.Keys(f.widgets))
}

// writeJSON writes a JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// pveToken is the Authorization header of the Proxmox API token the suite seeds.
const pveToken = "PVEAPIToken=kbridge@pve!kbridge=pve-secret" // #nosec G101 -- fake token of the test API.

// fakeProxmox emulates the Proxmox VE behaviours the storage descriptor works around, such as a 500 for a missing storage.
type fakeProxmox struct {
	mu       sync.Mutex
	storages map[string]*pveStorage
	updates  int
}

// pveStorage is the stored configuration of one storage.
type pveStorage struct {
	Type, Path, Server, Export string
	Content                    []string
	Disable                    bool
}

// pveParams are the parameters the fake accepts; like Proxmox, it refuses unknown ones and takes booleans as integers.
type pveParams struct {
	Storage string  `json:"storage"`
	Type    string  `json:"type"`
	Content *string `json:"content"`
	Path    string  `json:"path"`
	Server  string  `json:"server"`
	Export  string  `json:"export"`
	Disable *int    `json:"disable"`
}

// ServeHTTP routes /api2/json/storage requests.
func (f *fakeProxmox) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != pveToken {
		pveError(w, http.StatusUnauthorized, nil)
		return
	}
	const prefix = "/api2/json/storage"
	id, hasID := strings.CutPrefix(r.URL.Path, prefix+"/")
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodGet:
		f.list(w)
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		f.create(w, r)
	case !hasID || f.storages[id] == nil:
		pveError(w, http.StatusInternalServerError, nil)
	case r.Method == http.MethodPut:
		f.update(w, r, f.storages[id])
	case r.Method == http.MethodDelete:
		delete(f.storages, id)
		writeJSON(w, http.StatusOK, map[string]any{"data": nil})
	default:
		pveError(w, http.StatusNotImplemented, nil)
	}
}

// list returns content in reverse order, to prove that order alone is not drift.
func (f *fakeProxmox) list(w http.ResponseWriter) {
	data := []any{}
	for _, id := range slices.Sorted(maps.Keys(f.storages)) {
		s := f.storages[id]
		content := slices.Clone(s.Content)
		slices.Reverse(content)
		e := map[string]any{"storage": id, "type": s.Type, "content": strings.Join(content, ","), "digest": "d1"}
		for k, v := range map[string]string{"path": s.Path, "server": s.Server, "export": s.Export} {
			if v != "" {
				e[k] = v
			}
		}
		if s.Disable {
			e["disable"] = 1
		}
		data = append(data, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// create implements POST /storage with the dir and nfs required parameters.
func (f *fakeProxmox) create(w http.ResponseWriter, r *http.Request) {
	in, ok := decodePVE(w, r)
	if !ok {
		return
	}
	switch {
	case in.Storage == "" || in.Content == nil:
		pveError(w, http.StatusBadRequest, map[string]string{"storage": "property is missing and it is not optional"})
	case f.storages[in.Storage] != nil:
		pveError(w, http.StatusInternalServerError, nil)
	case in.Type == "dir" && in.Path == "", in.Type == "nfs" && (in.Server == "" || in.Export == ""):
		pveError(w, http.StatusBadRequest, map[string]string{"type": "missing type specific parameters"})
	case in.Type != "dir" && in.Type != "nfs":
		pveError(w, http.StatusBadRequest, map[string]string{"type": "value does not have a value in the enumeration"})
	default:
		s := &pveStorage{Type: in.Type, Path: in.Path, Server: in.Server, Export: in.Export, Content: strings.Split(*in.Content, ",")}
		if in.Type == "nfs" && s.Path == "" {
			s.Path = "/mnt/pve/" + in.Storage
		}
		s.Disable = in.Disable != nil && *in.Disable == 1
		f.storages[in.Storage] = s
		writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"storage": in.Storage, "type": in.Type}})
	}
}

// update implements PUT /storage/{storage}, which refuses the fixed parameters.
func (f *fakeProxmox) update(w http.ResponseWriter, r *http.Request, s *pveStorage) {
	in, ok := decodePVE(w, r)
	if !ok {
		return
	}
	if in.Storage != "" || in.Type != "" || in.Path != "" || in.Server != "" || in.Export != "" {
		pveError(w, http.StatusInternalServerError, nil)
		return
	}
	f.updates++
	if in.Content != nil {
		s.Content = strings.Split(*in.Content, ",")
	}
	if in.Disable != nil {
		s.Disable = *in.Disable == 1
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": nil})
}

// decodePVE decodes a JSON parameter body and answers 400 when it is not one.
func decodePVE(w http.ResponseWriter, r *http.Request) (pveParams, bool) {
	var in pveParams
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if r.Header.Get("Content-Type") != "application/json" || dec.Decode(&in) != nil {
		pveError(w, http.StatusBadRequest, map[string]string{"body": "invalid parameters"})
		return in, false
	}
	return in, true
}

// storage returns a copy of a stored storage.
func (f *fakeProxmox) storage(id string) (pveStorage, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.storages[id]
	if !ok {
		return pveStorage{}, false
	}
	return *s, true
}

// put stores a storage created outside kbridge.
func (f *fakeProxmox) put(id string, s pveStorage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.storages[id] = &s
}

// remove deletes a storage outside kbridge.
func (f *fakeProxmox) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.storages, id)
}

// updateCount returns the number of accepted updates.
func (f *fakeProxmox) updateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.updates
}

// pveError writes a Proxmox error: a null data and, for parameter errors, a field map.
func pveError(w http.ResponseWriter, status int, fields map[string]string) {
	body := map[string]any{"data": nil}
	if fields != nil {
		body["message"] = "Parameter verification failed.\n"
		body["errors"] = fields
	}
	writeJSON(w, status, body)
}

// dnsZone is the zone identifier the DNS fake serves.
const dnsZone = "0123456789abcdef0123456789abcdef"

// fakeDNS emulates the Cloudflare DNS records API of one zone: assigned identifiers, normalized values, automatic TTL when proxied.
type fakeDNS struct {
	mu      sync.Mutex
	records map[string]map[string]any
	next    int
	// creates counts the create requests, so that a test can tell an adoption from a create.
	creates int
	// reads counts the requests for one record, and failing lists the records whose reads fail.
	reads   int
	failing map[string]bool
}

// ServeHTTP routes /client/v4/zones/<zone>/dns_records requests.
func (f *fakeDNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer cf-token" {
		cfError(w, http.StatusForbidden, 10000, "Authentication error")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/client/v4/zones" {
		cfResult(w, []any{map[string]any{"id": dnsZone}})
		return
	}
	prefix := "/client/v4/zones/" + dnsZone + "/dns_records"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		cfError(w, http.StatusNotFound, 7003, "Could not route to "+r.URL.Path)
		return
	}
	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/")
	rec := f.records[id]
	if r.Method == http.MethodGet && id != "" {
		f.reads++
		if f.failing[id] {
			cfError(w, http.StatusInternalServerError, 1000, "temporarily unavailable")
			return
		}
	}
	switch {
	case r.Method == http.MethodPost && id == "":
		f.creates++
		f.create(w, r)
	case r.Method == http.MethodGet && id == "":
		list := []any{}
		for _, rec := range f.records {
			list = append(list, rec)
		}
		cfResult(w, list)
	case rec == nil:
		cfError(w, http.StatusNotFound, 81044, "Record does not exist.")
	case r.Method == http.MethodGet:
		cfResult(w, rec)
	case r.Method == http.MethodPatch:
		var in map[string]any
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			cfError(w, http.StatusBadRequest, 9207, "invalid body")
			return
		}
		maps.Copy(rec, in)
		normalizeRecord(rec)
		cfResult(w, rec)
	case r.Method == http.MethodDelete:
		delete(f.records, id)
		cfResult(w, map[string]any{"id": id})
	default:
		cfError(w, http.StatusBadRequest, 9000, "invalid request")
	}
}

// create implements Create DNS Record.
func (f *fakeDNS) create(w http.ResponseWriter, r *http.Request) {
	var rec map[string]any
	if json.NewDecoder(r.Body).Decode(&rec) != nil || rec["name"] == nil || rec["type"] == nil || rec["content"] == nil {
		cfError(w, http.StatusBadRequest, 9207, "invalid body")
		return
	}
	f.next++
	rec["id"] = fmt.Sprintf("%032x", f.next)
	rec["proxiable"] = true
	normalizeRecord(rec)
	f.records[rec["id"].(string)] = rec
	cfResult(w, rec)
}

// normalizeRecord applies the defaults and normal forms Cloudflare applies.
func normalizeRecord(rec map[string]any) {
	rec["name"] = strings.ToLower(rec["name"].(string))
	if rec["type"] != "TXT" {
		rec["content"] = strings.TrimSuffix(strings.ToLower(rec["content"].(string)), ".")
	}
	// The API returns "comment": null for a record without one.
	if c, _ := rec["comment"].(string); c == "" {
		rec["comment"] = nil
	}
	if rec["proxied"] == nil {
		rec["proxied"] = false
	}
	if rec["proxied"] == true || rec["ttl"] == nil {
		rec["ttl"] = 1
	}
}

// seed adds a record as someone outside kbridge would, and returns its identifier.
func (f *fakeDNS) seed(rec map[string]any) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	id := fmt.Sprintf("%032x", f.next)
	rec["id"], rec["proxiable"] = id, true
	normalizeRecord(rec)
	f.records[id] = rec
	return id
}

// createCount returns the number of create requests received.
func (f *fakeDNS) createCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates
}

// readCount returns the number of requests for one record.
func (f *fakeDNS) readCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// failReads makes the reads of one record fail, or succeed again.
func (f *fakeDNS) failReads(id string, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failing == nil {
		f.failing = map[string]bool{}
	}
	f.failing[id] = fail
}

// record returns a copy of a record.
func (f *fakeDNS) record(id string) (map[string]any, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rec, ok := f.records[id]
	return maps.Clone(rec), ok
}

// mutate changes a record as someone outside kbridge would.
func (f *fakeDNS) mutate(id string, change func(map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f.records[id])
}

// remove deletes a record as someone outside kbridge would.
func (f *fakeDNS) remove(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.records, id)
}

// storeID is the Secrets Store of the fake Cloudflare account.
const storeID = "fedcba9876543210fedcba9876543210"

// storeSecret keeps the value apart from the returned fields: like Cloudflare, the fake never returns it.
type storeSecret struct {
	fields map[string]any
	value  string
}

// fakeSecretsStore emulates the Cloudflare Secrets Store API of one store: bulk create, unique names, sorted scopes, write-only value.
type fakeSecretsStore struct {
	mu      sync.Mutex
	secrets map[string]*storeSecret
	next    int
	patches int
}

// ServeHTTP routes /client/v4/accounts/acc-1/secrets_store/stores/<store>/secrets requests.
func (f *fakeSecretsStore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer cf-token" {
		cfError(w, http.StatusForbidden, 10000, "Authentication error")
		return
	}
	prefix := "/client/v4/accounts/acc-1/secrets_store/stores/" + storeID + "/secrets"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		cfError(w, http.StatusNotFound, 1001, "store_not_found")
		return
	}
	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, prefix), "/")
	s := f.secrets[id]
	switch {
	case r.Method == http.MethodPost && id == "":
		f.create(w, r)
	case s == nil:
		cfError(w, http.StatusNotFound, 1001, "secret_not_found")
	case r.Method == http.MethodGet:
		cfResult(w, s.fields)
	case r.Method == http.MethodPatch:
		f.patch(w, r, s)
	case r.Method == http.MethodDelete:
		delete(f.secrets, id)
		cfResult(w, nil)
	default:
		cfError(w, http.StatusBadRequest, 1001, "invalid request")
	}
}

// create implements the bulk Create Secrets call for a list of one secret.
func (f *fakeSecretsStore) create(w http.ResponseWriter, r *http.Request) {
	var in []map[string]any
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 1 {
		cfError(w, http.StatusBadRequest, 1001, "invalid_json_body")
		return
	}
	value, _ := in[0]["value"].(string)
	if value == "" {
		cfError(w, http.StatusBadRequest, 1001, "secret_value_empty")
		return
	}
	for _, s := range f.secrets {
		if s.fields["name"] == in[0]["name"] {
			cfError(w, http.StatusBadRequest, 1003, fmt.Sprintf("secret_name_already_exists: %v", in[0]["name"]))
			return
		}
	}
	f.next++
	id := fmt.Sprintf("%032x", f.next)
	fields := map[string]any{"id": id, "store_id": storeID, "name": in[0]["name"], "comment": in[0]["comment"], "status": "pending"}
	fields["scopes"] = sortedScopes(in[0]["scopes"])
	f.secrets[id] = &storeSecret{fields: fields, value: value}
	cfResult(w, []any{fields})
}

// patch implements Patch Secret: value, scopes and comment only.
func (f *fakeSecretsStore) patch(w http.ResponseWriter, r *http.Request, s *storeSecret) {
	var in map[string]any
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		cfError(w, http.StatusBadRequest, 1001, "invalid_json_body")
		return
	}
	if _, ok := in["name"]; ok {
		cfError(w, http.StatusBadRequest, 1001, "unknown_field")
		return
	}
	f.patches++
	if v, ok := in["value"].(string); ok {
		s.value = v
	}
	if scopes, ok := in["scopes"]; ok {
		s.fields["scopes"] = sortedScopes(scopes)
	}
	if c, ok := in["comment"]; ok {
		s.fields["comment"] = c
	}
	cfResult(w, s.fields)
}

// sortedScopes returns scopes in the sorted order Cloudflare answers with.
func sortedScopes(v any) []any {
	var out []string
	for _, s := range v.([]any) {
		out = append(out, s.(string))
	}
	slices.Sort(out)
	return toAny(out)
}

// toAny converts a string slice for a JSON answer.
func toAny(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// byName returns the fields and value of the secret with name, and the number of patches so far.
func (f *fakeSecretsStore) byName(name string) (fields map[string]any, value string, patches int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.secrets {
		if s.fields["name"] == name {
			return maps.Clone(s.fields), s.value, f.patches
		}
	}
	return nil, "", f.patches
}

// fakeCloud serves every fake on one TLS server, whatever the host, so that the shipped descriptors run unchanged.
type fakeCloud struct {
	s3      *fakeS3
	r2      *fakeR2
	dns     *fakeDNS
	secrets *fakeSecretsStore
	pve     *fakeProxmox
	widgets *fakeWidgets
	srv     *httptest.Server
}

// newFakeCloud starts the fake cloud.
func newFakeCloud() *fakeCloud {
	fc := &fakeCloud{
		s3:      &fakeS3{buckets: map[string]*s3Bucket{}},
		r2:      &fakeR2{buckets: map[string]*r2Bucket{}, recreateBlocked: map[string]bool{}},
		dns:     &fakeDNS{records: map[string]map[string]any{}},
		secrets: &fakeSecretsStore{secrets: map[string]*storeSecret{}},
		pve:     &fakeProxmox{storages: map[string]*pveStorage{}},
		widgets: &fakeWidgets{widgets: map[string]*widget{}},
	}
	fc.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.Host, ".amazonaws.com"):
			fc.s3.ServeHTTP(w, r)
		case r.Host == "api.widgets.test":
			fc.widgets.ServeHTTP(w, r)
		case r.Host == "pve.example.internal:8006":
			fc.pve.ServeHTTP(w, r)
		case strings.HasPrefix(r.URL.Path, "/client/v4/zones"):
			fc.dns.ServeHTTP(w, r)
		case strings.Contains(r.URL.Path, "/secrets_store/"):
			fc.secrets.ServeHTTP(w, r)
		default:
			fc.r2.ServeHTTP(w, r)
		}
	}))
	return fc
}

// transport dials the fake cloud for every host.
func (fc *fakeCloud) transport() http.RoundTripper {
	addr := fc.srv.Listener.Addr().String()
	return &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // #nosec G402 -- test server with a self-signed certificate.
	}
}
