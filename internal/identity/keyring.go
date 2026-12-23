package identity

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/apv022/sol/internal/fsutil"
)

// KeyringFile is the name of the keyring file inside a keyring directory.
const KeyringFile = "identity.key"

const ctxKeyring = "sol keyring v2"

// ctxKeyringV1 starts a keyring of the Ed25519 era; Open reports it as ErrOldKeyring so the
// daemon can upgrade the data directory (design/PQ_IDENTITY.md §Upgrade).
const ctxKeyringV1 = "sol keyring v1"

// Keyring errors.
var (
	ErrExists     = errors.New("identity: a keyring already exists in this directory")
	ErrNoKeyring  = errors.New("identity: no keyring in this directory")
	ErrNotAdmin   = errors.New("identity: this device does not hold the person key")
	ErrNoPerson   = errors.New("identity: this device has not joined a person yet")
	ErrWrongWords = errors.New("identity: these words belong to another identity")
	ErrSelf       = errors.New("identity: a device cannot remove itself")
	ErrNoBackup   = errors.New("identity: no unconfirmed recovery words are stored")
	// ErrOldKeyring means the directory holds an Ed25519-era keyring (before ML-DSA).
	ErrOldKeyring = errors.New("identity: this keyring is from before the switch to post-quantum keys")
)

// Keyring holds the keys of one device, stored in one directory: the device
// key D, the person key P if this is an admin device, the recovery entropy
// until the person confirms the paper backup, and the current person
// certificate, device list and this device's endpoint record.
//
// Everything lives in a single file (KeyringFile, 0600, directory 0700)
// replaced atomically on every change, so a crash during a rotation can
// never leave a new P next to an old certificate. A Keyring is safe for
// concurrent use; it never logs or returns its private keys except through
// Signer, which the handshake and TLS need.
type Keyring struct {
	mu  sync.Mutex
	dir string
	st  state
	cl  *DeviceList // the contact form of the device list (redact.go); nil until signed or adopted
}

// state is the on-disk content. Methods build a new state, persist it, and
// only then swap it in, so memory never runs ahead of disk.
type state struct {
	device  PrivateKey
	person  PrivateKey       // zero unless admin
	pair    *ecdh.PrivateKey // static X25519 pair key (toraccess.go, nearby.go)
	entropy []byte           // nil once the backup is confirmed
	pc      *PersonCert      // nil until the device belongs to a person
	dl      *DeviceList
	ep      EndpointRecord
}

func (s state) marshal() []byte {
	var e enc
	e.str(ctxKeyring)
	e.lp(s.device.Seed())
	e.lp(s.pair.Bytes())
	var pseed, pc, dl []byte
	if !s.person.IsZero() {
		pseed = s.person.Seed()
	}
	if s.pc != nil {
		pc, dl = s.pc.Marshal(), s.dl.Marshal()
	}
	e.lp(pseed)
	e.lp(s.entropy)
	e.lp(pc)
	e.lp(dl)
	e.lp(s.ep.Marshal())
	return e.b
}

func parseState(b []byte) (state, error) {
	d := dec{b: b}
	if ctx := d.str(); ctx == ctxKeyringV1 {
		return state{}, ErrOldKeyring
	} else if d.err == nil && ctx != ctxKeyring {
		d.fail()
	}
	dseed, pairSeed, pseed, ent, pc, dl, ep := d.lp(), d.lp(), d.lp(), d.lp(), d.lp(), d.lp(), d.lp()
	if err := d.done(); err != nil {
		return state{}, fmt.Errorf("keyring file: %w", err)
	}
	bad := errors.New("identity: keyring file is corrupt")
	if len(dseed) != SeedSize || (len(pseed) != 0 && len(pseed) != SeedSize) ||
		(len(ent) != 0 && len(ent) != EntropySize) || (len(pc) == 0) != (len(dl) == 0) {
		return state{}, bad
	}
	var s state
	var err error
	if s.device, err = KeyFromSeed(dseed); err != nil {
		return state{}, bad
	}
	if s.pair, err = ecdh.X25519().NewPrivateKey(pairSeed); err != nil {
		return state{}, bad
	}
	if len(pseed) != 0 {
		if s.person, err = KeyFromSeed(pseed); err != nil {
			return state{}, bad
		}
	}
	if len(ent) != 0 {
		s.entropy = ent
	}
	if len(pc) != 0 {
		c, err1 := ParsePersonCert(pc)
		l, err2 := ParseDeviceList(dl)
		if err1 != nil || err2 != nil {
			return state{}, bad
		}
		s.pc, s.dl = &c, &l
	}
	if s.ep, err = ParseEndpointRecord(ep); err != nil {
		return state{}, bad
	}
	return s, nil
}

func (k *Keyring) path() string { return filepath.Join(k.dir, KeyringFile) }

// commit persists s and makes it current. Callers hold k.mu.
func (k *Keyring) commit(s state) error {
	if err := fsutil.WriteFileAtomic(k.path(), s.marshal(), 0o600); err != nil {
		return fmt.Errorf("writing keyring: %w", err)
	}
	k.st = s
	k.signContactLocked()
	return nil
}

// prepare creates dir (0700) and refuses if a keyring is already there.
func prepare(dir string) (*Keyring, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	k := &Keyring{dir: dir}
	if _, err := os.Stat(k.path()); err == nil {
		return nil, ErrExists
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return k, nil
}

func newKey() (PrivateKey, error) { return NewKey() }

// newPerson issues a fresh P, a person certificate signed by r, and a device
// list signed by P holding devs. prevPC and prevDL are the seqs to exceed.
func newPerson(r PrivateKey, name string, devs []Device, prevPC, prevDL uint64, now time.Time) (PrivateKey, *PersonCert, *DeviceList, error) {
	p, err := newKey()
	if err != nil {
		return PrivateKey{}, nil, nil, err
	}
	pc := &PersonCert{Person: r.Ref(), Root: r.PublicKey(), Seq: nextSeq(prevPC, now), Key: p.PublicKey(),
		Issued: unix(now), Name: name}
	if err := pc.Sign(r); err != nil {
		return PrivateKey{}, nil, nil, err
	}
	dl := &DeviceList{Person: r.Ref(), Seq: nextSeq(prevDL, now), Devices: devs}
	if err := dl.Sign(p); err != nil {
		return PrivateKey{}, nil, nil, err
	}
	return p, pc, dl, nil
}

func emptyEndpoints(d PrivateKey, pair *ecdh.PrivateKey, now time.Time) (EndpointRecord, error) {
	ep := EndpointRecord{Device: d.PublicKey(), Seq: nextSeq(0, now), Pair: pair.PublicKey().Bytes()}
	return ep, ep.Sign(d)
}

func newPair() (*ecdh.PrivateKey, error) { return ecdh.X25519().GenerateKey(rand.Reader) }

// Create sets up a new identity on first run: fresh entropy (kept until
// ConfirmBackup), R derived from it, a new P and D, the first person
// certificate, and a device list holding this device as admin.
func Create(dir, personName, deviceName string, now time.Time) (*Keyring, error) {
	entropy := make([]byte, EntropySize)
	if _, err := rand.Read(entropy); err != nil {
		return nil, err
	}
	return create(dir, entropy, true, personName, deviceName, now)
}

// Restore sets up this device from the 24 words after every device was lost:
// a new D, a new P, a person certificate whose seq is above any earlier one
// (it is floored at the current time, see nextSeq), and a new device list
// holding only this device. Contacts accept it because R signed it.
func Restore(dir string, words []string, personName, deviceName string, now time.Time) (*Keyring, error) {
	return RestoreAbove(dir, words, personName, deviceName, 0, 0, now)
}

// RestoreAbove is Restore with floors: the new person certificate's seq is above pcSeq and the
// new device list's above dlSeq. A restoring device passes the seqs of the newest bundle a
// surviving device or a contact still holds (session.Recover), so contacts accept the restored
// identity even when this device's clock is behind (IDENTITY.md, Implementation notes).
func RestoreAbove(dir string, words []string, personName, deviceName string, pcSeq, dlSeq uint64, now time.Time) (*Keyring, error) {
	entropy, err := WordsToEntropy(words)
	if err != nil {
		return nil, err
	}
	return create(dir, entropy, false, personName, deviceName, now, pcSeq, dlSeq)
}

func create(dir string, entropy []byte, keepEntropy bool, personName, deviceName string, now time.Time, floors ...uint64) (*Keyring, error) {
	if err := checkText(deviceName, "device name", MaxNameLen); err != nil {
		return nil, err
	}
	k, err := prepare(dir)
	if err != nil {
		return nil, err
	}
	r, err := RecoveryKey(entropy)
	if err != nil {
		return nil, err
	}
	d, err := newKey()
	if err != nil {
		return nil, err
	}
	pair, err := newPair()
	if err != nil {
		return nil, err
	}
	self := Device{Key: d.PublicKey(), Pair: pair.PublicKey().Bytes(), Name: deviceName, Flags: FlagAdmin, Added: unix(now)}
	var prevPC, prevDL uint64
	if len(floors) == 2 {
		prevPC, prevDL = floors[0], floors[1]
	}
	p, pc, dl, err := newPerson(r, personName, []Device{self}, prevPC, prevDL, now)
	if err != nil {
		return nil, err
	}
	ep, err := emptyEndpoints(d, pair, now)
	if err != nil {
		return nil, err
	}
	s := state{device: d, person: p, pair: pair, pc: pc, dl: dl, ep: ep}
	if keepEntropy {
		s.entropy = entropy
	} else {
		defer clear(entropy)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k, k.commit(s)
}

// NewDevice creates a keyring holding only a device key, for a device that
// will join an existing identity; Adopt then installs the device list an
// admin device signed for it.
func NewDevice(dir string, now time.Time) (*Keyring, error) {
	k, err := prepare(dir)
	if err != nil {
		return nil, err
	}
	d, err := newKey()
	if err != nil {
		return nil, err
	}
	pair, err := newPair()
	if err != nil {
		return nil, err
	}
	ep, err := emptyEndpoints(d, pair, now)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k, k.commit(state{device: d, pair: pair, ep: ep})
}

// Open loads the keyring stored in dir.
func Open(dir string) (*Keyring, error) {
	k := &Keyring{dir: dir}
	b, err := os.ReadFile(k.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoKeyring
	} else if err != nil {
		return nil, err
	}
	if k.st, err = parseState(b); err != nil {
		return nil, err
	}
	k.loadContactList()
	k.signContactLocked() // an admin device upgraded from before the contact form signs one now
	return k, nil
}

// Endpoints returns this device's current signed endpoint record. Unlike
// Bundle it works before the device has joined a person: the join handshake
// presents only this record.
func (k *Keyring) Endpoints() EndpointRecord {
	k.mu.Lock()
	defer k.mu.Unlock()
	ep := k.st.ep
	ep.Endpoints = append([]Endpoint(nil), ep.Endpoints...)
	return ep
}

// DevicePublic returns this device's Ref (its device ID's bytes).
func (k *Keyring) DevicePublic() Ref {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.st.device.Ref()
}

// DeviceKey returns this device's public key D.
func (k *Keyring) DeviceKey() PublicKey {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.st.device.PublicKey()
}

// Signer returns the device key as a crypto.Signer, for handshake
// signatures and the device's TLS certificate.
func (k *Keyring) Signer() crypto.Signer {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.st.device
}

// Person returns the person's Ref (the person ID's bytes), or nil before the device has joined
// a person.
func (k *Keyring) Person() Ref {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc == nil {
		return nil
	}
	return k.st.pc.Person
}

// IsAdmin reports whether this device holds the current P.
func (k *Keyring) IsAdmin() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return !k.st.person.IsZero()
}

// Bundle returns this device's identity bundle for handshakes.
func (k *Keyring) Bundle() (Bundle, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.bundleLocked()
}

func (k *Keyring) bundleLocked() (Bundle, error) {
	if k.st.pc == nil {
		return Bundle{}, ErrNoPerson
	}
	dl := *k.st.dl
	dl.Devices = append([]Device(nil), dl.Devices...)
	return Bundle{Person: *k.st.pc, Devices: dl, Endpoints: k.st.ep}, nil
}

// PendingWords returns the recovery words while the backup is unconfirmed.
func (k *Keyring) PendingWords() ([]string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.entropy == nil {
		return nil, false
	}
	w, err := EntropyToWords(k.st.entropy)
	return w, err == nil
}

// ConfirmBackup records that the person wrote the words down: the entropy is
// removed from disk and memory, leaving only the paper copy.
func (k *Keyring) ConfirmBackup() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.entropy == nil {
		return ErrNoBackup
	}
	old := k.st.entropy
	s := k.st
	s.entropy = nil
	if err := k.commit(s); err != nil {
		return err
	}
	clear(old)
	return nil
}

// signList signs a modified copy of the device list with P and commits it.
// Callers hold k.mu.
func (k *Keyring) signList(devs []Device, now time.Time) (DeviceList, error) {
	if k.st.pc == nil {
		return DeviceList{}, ErrNoPerson
	}
	if k.st.person.IsZero() {
		return DeviceList{}, ErrNotAdmin
	}
	dl := &DeviceList{Person: k.st.pc.Person, Seq: nextSeq(k.st.dl.Seq, now), Devices: devs}
	if err := dl.Sign(k.st.person); err != nil {
		return DeviceList{}, err
	}
	s := k.st
	s.dl = dl
	if err := k.commit(s); err != nil {
		return DeviceList{}, err
	}
	return *dl, nil
}

// AddDevice adds (or updates) a device in the device list; admin only. It
// returns the new signed list, to send to the device and push to contacts.
// Setting FlagAdmin only records the role; handing P to that device is the
// caller's job. pair is the device's pair key (from its endpoint record).
func (k *Keyring) AddDevice(pub PublicKey, pair []byte, name string, flags uint64, now time.Time) (DeviceList, error) {
	if err := checkKey(pub, "device"); err != nil {
		return DeviceList{}, err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.dl == nil {
		return DeviceList{}, ErrNoPerson
	}
	entry := Device{Key: append(PublicKey(nil), pub...), Pair: append([]byte(nil), pair...), Name: name, Flags: flags, Added: unix(now)}
	var devs []Device
	for _, d := range k.st.dl.Devices {
		if bytes.Equal(d.Key, pub) {
			entry.Added = d.Added
			continue
		}
		devs = append(devs, d)
	}
	return k.signList(append(devs, entry), now)
}

// RemoveDevice removes a device from the device list; admin only. If it was
// an admin device, also rotate P with RotatePerson, since it held P.
func (k *Keyring) RemoveDevice(pub Ref, now time.Time) (DeviceList, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.dl == nil {
		return DeviceList{}, ErrNoPerson
	}
	if pub.Equal(k.st.device.Ref()) {
		return DeviceList{}, ErrSelf
	}
	var devs []Device
	for _, d := range k.st.dl.Devices {
		if !d.Ref().Equal(pub) {
			devs = append(devs, d)
		}
	}
	if len(devs) == len(k.st.dl.Devices) {
		return DeviceList{}, ErrNotInList
	}
	return k.signList(devs, now)
}

// RotatePerson issues a new P from the words (after an admin device was
// lost): a new person certificate, which makes every older P useless, and the
// current device list re-signed by the new P. This device becomes its only
// holder, so the admin flag is cleared on every other device. Any device of
// the person may do this; the words must match this identity.
func (k *Keyring) RotatePerson(words []string, now time.Time) error {
	entropy, err := WordsToEntropy(words)
	if err != nil {
		return err
	}
	r, err := RecoveryKey(entropy)
	clear(entropy)
	if err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc == nil {
		return ErrNoPerson
	}
	if !r.Ref().Equal(k.st.pc.Person) {
		return ErrWrongWords
	}
	self := k.st.device.Ref()
	devs := make([]Device, 0, len(k.st.dl.Devices))
	for _, d := range k.st.dl.Devices {
		if d.Ref().Equal(self) {
			d.Flags |= FlagAdmin
		} else {
			d.Flags &^= FlagAdmin
		}
		devs = append(devs, d)
	}
	p, pc, dl, err := newPerson(r, k.st.pc.Name, devs, k.st.pc.Seq, k.st.dl.Seq, now)
	if err != nil {
		return err
	}
	s := k.st
	s.person, s.pc, s.dl = p, pc, dl
	return k.commit(s)
}

// Adopt installs a newer person certificate and device list signed elsewhere
// (from an admin device, or the join flow on a NewDevice keyring). It
// verifies the chain, refuses rollbacks, and refuses a list that no longer
// contains this device (ErrNotInList: the device was removed). If the person
// certificate names a P other than the one held here, the stale P is
// dropped.
func (k *Keyring) Adopt(pc PersonCert, dl DeviceList) error {
	if err := pc.Verify(); err != nil {
		return fmt.Errorf("person certificate: %w", err)
	}
	if !bytes.Equal(dl.Person, pc.Person) {
		return fmt.Errorf("device list: %w: belongs to another person", ErrInvalid)
	}
	if err := dl.Verify(pc.Key); err != nil {
		return fmt.Errorf("device list: %w", err)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc != nil {
		if !bytes.Equal(pc.Person, k.st.pc.Person) {
			return invalid("certificate is for another person")
		}
		newer, err := compareIdentity(&cached{pc: *k.st.pc, dl: *k.st.dl}, Bundle{Person: pc, Devices: dl})
		if err != nil {
			return err
		}
		if !newer {
			return ErrStale
		}
	}
	// Asked after the order: a list older than mine may simply be from before this device joined.
	if _, ok := dl.Find(k.st.device.Ref()); !ok {
		return ErrNotInList
	}
	s := k.st
	s.pc, s.dl = &pc, &dl
	if !s.person.IsZero() && !bytes.Equal(s.person.PublicKey(), pc.Key) {
		s.person = PrivateKey{}
	}
	// A list that no longer marks this device admin demotes it: it lets go of its copy of P.
	// (A device that will not cooperate, a lost one, is cut off by rotating P with the words.)
	if me, _ := dl.Find(k.st.device.Ref()); !s.person.IsZero() && !me.Admin() {
		s.person = PrivateKey{}
	}
	return k.commit(s)
}

// PersonSeed returns the seed of P, to hand to another of my devices that is becoming an
// admin (and only for that: callers must never log or store it elsewhere). ErrNotAdmin on a
// device without P.
func (k *Keyring) PersonSeed() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.person.IsZero() {
		return nil, ErrNotAdmin
	}
	return k.st.person.Seed(), nil
}

// TakePersonKey makes this device an admin with the P seed another admin device handed over.
// It accepts only the current P (the one the person certificate names) and only if the
// current device list marks this device admin, so a device holding an old P, or one that
// was not promoted, cannot push a key here.
func (k *Keyring) TakePersonKey(seed []byte) error {
	p, err := KeyFromSeed(seed)
	if err != nil {
		return invalid("person key seed has the wrong size")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc == nil {
		return ErrNoPerson
	}
	if !bytes.Equal(p.PublicKey(), k.st.pc.Key) {
		return invalid("not the current person key")
	}
	if me, ok := k.st.dl.Find(k.st.device.Ref()); !ok || !me.Admin() {
		return invalid("the device list does not make this device an admin")
	}
	s := k.st
	s.person = p
	return k.commit(s)
}

// SetEndpoints signs and stores a new endpoint record for this device.
func (k *Keyring) SetEndpoints(eps []Endpoint, now time.Time) (EndpointRecord, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	ep := EndpointRecord{Device: k.st.device.PublicKey(), Seq: nextSeq(k.st.ep.Seq, now),
		Pair: k.st.pair.PublicKey().Bytes(), Endpoints: append([]Endpoint(nil), eps...)}
	if err := ep.Sign(k.st.device); err != nil {
		return EndpointRecord{}, err
	}
	s := k.st
	s.ep = ep
	if err := k.commit(s); err != nil {
		return EndpointRecord{}, err
	}
	return ep, nil
}

// IssueAgent signs an agent certificate for agent key g with this device's
// key. ttl 0 means DefaultAgentTTL; more than MaxAgentTTL is refused.
func (k *Keyring) IssueAgent(g PublicKey, name string, scopes []string, ttl time.Duration, now time.Time) (AgentCert, error) {
	if ttl == 0 {
		ttl = DefaultAgentTTL
	}
	if ttl < time.Second || ttl > MaxAgentTTL {
		return AgentCert{}, invalid("agent lifetime must be between 1s and %v", MaxAgentTTL)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.st.pc == nil {
		return AgentCert{}, ErrNoPerson
	}
	c := AgentCert{Person: k.st.pc.Person, Device: k.st.device.PublicKey(),
		Agent: append(PublicKey(nil), g...), Name: name, Issued: unix(now),
		Expires: unix(now) + uint64(ttl/time.Second), Scopes: append([]string(nil), scopes...)}
	if err := c.Sign(k.st.device); err != nil {
		return AgentCert{}, err
	}
	return c, nil
}

// RenewAgent reissues c (same agent, name and scopes) from now for ttl. Only
// the device that issued c may renew it.
func (k *Keyring) RenewAgent(c AgentCert, ttl time.Duration, now time.Time) (AgentCert, error) {
	if !bytes.Equal(c.Device, k.DeviceKey()) {
		return AgentCert{}, invalid("agent certificate was issued by another device")
	}
	return k.IssueAgent(c.Agent, c.Name, c.Scopes, ttl, now)
}

// AnonymousTransport reports whether endpoints of the named transport hide where a device is
// ("tor", "i2p"): the only ones an anonymous contact may see or be reached over.
func AnonymousTransport(name string) bool { return name == "tor" || name == "i2p" }

// OnlyAnonymous returns eps without the entries of transports that reveal an address
// (WireGuard, TLS direct, clearnet, LAN): what an anonymous contact may see.
func OnlyAnonymous(eps []Endpoint) []Endpoint {
	var out []Endpoint
	for _, e := range eps {
		if AnonymousTransport(e.Transport) {
			out = append(out, e)
		}
	}
	return out
}

// AnonymousBundle is this device's bundle as an anonymous contact sees it: the same person
// certificate and device list, and an endpoint record with only the onion (and I2P) entries,
// signed by this device with the same seq as the full record (IDENTITY.md §Endpoint record).
// A contact only ever receives one of the two forms; switching a contact between them bumps
// the seq first (BumpEndpoints), so nobody holds both forms of one seq.
func (k *Keyring) AnonymousBundle() (Bundle, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.anonymousBundleLocked()
}

func (k *Keyring) anonymousBundleLocked() (Bundle, error) {
	if k.st.pc == nil {
		return Bundle{}, ErrNoPerson
	}
	dl := *k.st.dl
	dl.Devices = append([]Device(nil), dl.Devices...)
	// The pair key is in both forms: it is no more identifying than the device key beside it,
	// and an anonymous contact needs it for Tor client authorization.
	ep := EndpointRecord{Device: k.st.device.PublicKey(), Seq: k.st.ep.Seq, Pair: k.st.pair.PublicKey().Bytes(),
		Endpoints: OnlyAnonymous(k.st.ep.Endpoints)}
	if err := ep.Sign(k.st.device); err != nil {
		return Bundle{}, err
	}
	return Bundle{Person: *k.st.pc, Devices: dl, Endpoints: ep}, nil
}

// BumpEndpoints re-signs the endpoint record with the same entries and a higher seq, so the
// next record any peer receives (full or anonymous form) replaces whatever it holds.
func (k *Keyring) BumpEndpoints(now time.Time) (EndpointRecord, error) {
	return k.SetEndpoints(k.Endpoints().Endpoints, now)
}
