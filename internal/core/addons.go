package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/djm56/cairnbook/internal/addons"
	"github.com/djm56/cairnbook/internal/store"
)

// Add-ons (CONTRACT §9 item 93, PLAN M6.8 item 1 and D49, DESIGN §10.3). The add-ons are compiled into
// the binary and registered at start (internal/addons); the database holds only what an admin chose:
// whether each is on, and its settings. Every call here is an admin call in the sense of item 81: a key of
// any scope is session_required and a password session that is not an admin's is admin_only, both before
// every other check. An add-on is off until an admin turns it on.
//
// With CAIRNBOOK_ADDONS=off every add-on is forced off: the list says so, no add-on is active whatever
// its row says, and a change is refused, so the switch cannot be flipped while the server is in recovery.

// The audit actions of the add-on calls (DESIGN §5.6.9). None holds a setting's value.
const (
	addonEnableAction   = "addon.enable"
	addonDisableAction  = "addon.disable"
	addonSettingsAction = "addon.settings"
)

// msgAddonsForcedOff is the refusal of a change while CAIRNBOOK_ADDONS=off holds every add-on off.
const msgAddonsForcedOff = "Add-ons are forced off by CAIRNBOOK_ADDONS=off: unset it and restart the server to change them."

// SetAddons gives the Service the add-ons registered in this build and says whether CAIRNBOOK_ADDONS=off
// forces them all off. The server calls it once, before it serves a call; it is not safe to call while
// calls run. A Local never given a registry has none registered, which is what a build with no add-on is.
func (l *Local) SetAddons(reg *addons.Registry, forcedOff bool) {
	l.addons, l.addonsOff = reg, forcedOff
}

// AddonSettingValue is one setting of an add-on as the page shows it: the declared setting and its
// value now, in the text form of addons.Format (the default until an admin saves one).
type AddonSettingValue struct {
	addons.Setting
	Value string
}

// AddonInfo is one registered add-on as Admin > Add-ons shows it. Enabled is the stored switch and Active
// is Enabled with CAIRNBOOK_ADDONS=off taken into account, and with a stored provider key that cannot be
// opened (KeyState needs_key): only an active add-on may run its job or make a call. Job and Panel are "" for
// none. UpdatedAt is nil and UpdatedBy "" for an add-on nobody has changed. KeyState is one of the KeyNotSet,
// KeySet and KeyNeedsKey states of its provider key (addon_keys.go) and KeyLast4 the last four characters of a
// stored key, "" for none or for a short key; the key itself is in no field.
type AddonInfo struct {
	Key         string
	Name        string
	Description string
	Network     bool
	Job         string
	JobText     string
	Panel       string
	Enabled     bool
	Active      bool
	Settings    []AddonSettingValue
	UpdatedBy   string
	UpdatedAt   *time.Time
	KeyState    string
	KeyLast4    string
}

// AddonUnknown is a row of the addons table whose key no add-on of this build registers. It is ignored
// and reported, never an error.
type AddonUnknown struct {
	Key       string
	Enabled   bool
	UpdatedAt time.Time
}

// AddonListResult is what AddonList returns: the registered add-ons in key order, the rows no add-on
// owns, and whether CAIRNBOOK_ADDONS=off forces every add-on off.
type AddonListResult struct {
	Addons    []AddonInfo
	Unknown   []AddonUnknown
	ForcedOff bool
}

// AddonSetRequest turns the add-on Key on or off. RemoteAddr is the client address the audit event records.
type AddonSetRequest struct {
	Key        string
	Enabled    bool
	RemoteAddr string
}

// AddonSettingsRequest saves the settings of the add-on Key. Values holds the text of each field by setting
// key; a switch that is off may be left out. Every declared setting is saved, and a name the schema does
// not declare is invalid. RemoteAddr is the client address the audit event records.
type AddonSettingsRequest struct {
	Key        string
	Values     map[string]string
	RemoteAddr string
}

// AddonList lists the add-ons of this build with their state, and the stored rows no add-on owns (admin
// call, rule 13). It reads the rows in one snapshot. Errors: session_required, admin_only.
func (l *Local) AddonList(ctx context.Context) (*AddonListResult, error) {
	c, err := adminFor(ctx)
	if err != nil {
		return nil, err
	}
	res := &AddonListResult{Addons: []AddonInfo{}, Unknown: []AddonUnknown{}, ForcedOff: l.addonsOff}
	err = l.st.WithReadTx(ctx, func(q store.Querier) error {
		if _, err := requireActor(ctx, q, c, true); err != nil {
			return err
		}
		rows, err := store.ListAddons(ctx, q)
		if err != nil {
			return err
		}
		byKey := make(map[string]store.AddonRow, len(rows))
		for _, r := range rows {
			byKey[r.Key] = r
		}
		for _, a := range l.addons.All() {
			info := AddonInfo{
				Key: a.Key, Name: a.Name, Description: a.Description, Network: a.Network, Panel: a.Panel,
			}
			if a.Job != nil {
				info.Job, info.JobText = a.Job.Name, a.Job.Description
			}
			row, stored := byKey[a.Key] // an add-on with no row is off, with its default settings
			saved, err := decodeAddonSettings(row.Settings)
			if err != nil {
				return fmt.Errorf("core: settings of add-on %s: %w", a.Key, err)
			}
			ks, err := l.addonKeyState(ctx, q, a.Key)
			if err != nil {
				return err
			}
			info.KeyState, info.KeyLast4 = ks.State, ks.Last4
			info.Active = l.addonActive(row, stored, ks.State != KeyNeedsKey)
			if stored {
				info.Enabled = row.Enabled
				info.UpdatedBy = row.UpdatedByName
				at := row.UpdatedAt
				info.UpdatedAt = &at
			}
			for _, s := range a.Settings {
				val := s.DefaultText()
				if v, ok := saved[s.Key]; ok {
					val = addons.Format(v)
				}
				info.Settings = append(info.Settings, AddonSettingValue{Setting: s, Value: val})
			}
			res.Addons = append(res.Addons, info)
		}
		for _, r := range rows {
			if _, ok := l.addons.Get(r.Key); !ok {
				res.Unknown = append(res.Unknown, AddonUnknown{Key: r.Key, Enabled: r.Enabled, UpdatedAt: r.UpdatedAt})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// addonActive is the one expression of Active: the add-on has a stored row, the row is on,
// CAIRNBOOK_ADDONS=off is not in force, and its provider key, if one is stored, can be opened (keyUsable;
// false is the state needs_key, which is what a restore without the encryption key leaves). AddonList and
// AddonActive both use it, so what the page shows as active and what the scheduler starts cannot drift apart.
func (l *Local) addonActive(row store.AddonRow, stored, keyUsable bool) bool {
	return stored && row.Enabled && !l.addonsOff && keyUsable
}

// AddonActive reports whether the add-on with key is active now: registered in this build, on, not forced
// off by CAIRNBOOK_ADDONS=off, and with no stored provider key that it cannot open. An add-on this build does
// not register, and one with no stored row, is not active, and neither is an error. It is not a call a caller
// makes and takes no session: the scheduler asks it before it starts a job, and again while the job runs. It
// writes nothing, and reads the row afresh each time, so a switch an admin has just changed, or a key that was
// just set, is seen by the next call.
func (l *Local) AddonActive(ctx context.Context, key string) (bool, error) {
	if _, ok := l.addons.Get(key); !ok {
		return false, nil
	}
	row, err := store.GetAddon(ctx, l.st, key)
	stored := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if !l.addonActive(row, stored, true) {
		return false, nil // off, or forced off: the key does not matter, and is not read
	}
	usable, err := l.addonKeyUsable(ctx, l.st, key)
	if err != nil {
		return false, err
	}
	return l.addonActive(row, stored, usable), nil
}

// AddonUnknownKeys returns the keys in the addons table that no add-on of this build registers, in key
// order. It is not a call a caller makes: the server reads it once at start and logs each key, so a row
// left by a removed or not-yet-added add-on is reported and never fatal.
func (l *Local) AddonUnknownKeys(ctx context.Context) ([]string, error) {
	rows, err := store.ListAddons(ctx, l.st)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rows {
		if _, ok := l.addons.Get(r.Key); !ok {
			out = append(out, r.Key)
		}
	}
	return out, nil
}

// AddonSet turns an add-on on or off (admin call, rule 13). Off keeps its settings and every row it made.
// One account event, addon.enable or addon.disable, names the add-on and holds no setting. Errors:
// session_required, admin_only, invalid for a key of the wrong form, refused while CAIRNBOOK_ADDONS=off holds
// every add-on off and when the add-on is already in the state asked for, not_found for a key this build does
// not register.
func (l *Local) AddonSet(ctx context.Context, req AddonSetRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := requireActor(ctx, q, c, true)
		if err != nil {
			return err
		}
		// After the caller is read again, so a user who is no longer an admin gets admin_only whatever
		// else is wrong with the call (CONTRACT item 93: the role checks come before every other check).
		a, err := l.addonFor(req.Key)
		if err != nil {
			return err
		}
		row, err := store.GetAddon(ctx, q, a.Key)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if row.Enabled == req.Enabled {
			state := "off"
			if req.Enabled {
				state = "on"
			}
			return Refused("add-on %s is %s already", a.Key, state)
		}
		row.Key, row.Enabled, row.UpdatedBy, row.UpdatedAt = a.Key, req.Enabled, u.ID, now
		if err := store.SetAddon(ctx, q, row); err != nil {
			return err
		}
		action := addonDisableAction
		if req.Enabled {
			action = addonEnableAction
		}
		return actorOf(c, req.RemoteAddr).emit(ctx, q, now, action, 0, 0, map[string]any{"addon": a.Key})
	})
}

// AddonSettingsSet saves the settings of an add-on, whether it is on or off (admin call, rule 13). Every
// declared setting is checked against its schema before anything is written. When no value changed, nothing
// is written. Otherwise one account event, addon.settings, names the add-on and the settings that changed, and
// never a value. When the base URL of an add-on that makes network calls changes and a provider key is stored,
// the key is deleted in the same transaction and one addon.key_clear event, as the clear call writes, records
// it (the key is tied to the host it was entered for). Errors: session_required, admin_only, invalid for a key of the wrong form, a name the schema does not
// declare or a value that fails its setting, refused while CAIRNBOOK_ADDONS=off holds every add-on off,
// not_found for a key this build does not register.
func (l *Local) AddonSettingsSet(ctx context.Context, req AddonSettingsRequest) error {
	c, err := adminFor(ctx)
	if err != nil {
		return err
	}
	return l.st.WithTx(ctx, func(q store.Querier) error {
		now := l.now()
		u, err := requireActor(ctx, q, c, true)
		if err != nil {
			return err
		}
		// After the caller is read again, as in AddonSet.
		a, err := l.addonFor(req.Key)
		if err != nil {
			return err
		}
		next, err := checkAddonSettings(a, req.Values)
		if err != nil {
			return err
		}
		if err := checkAddonProjects(ctx, q, a, next); err != nil {
			return err
		}
		row, err := store.GetAddon(ctx, q, a.Key)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		before, err := decodeAddonSettings(row.Settings)
		if err != nil {
			return fmt.Errorf("core: settings of add-on %s: %w", a.Key, err)
		}
		var changed []string
		for _, s := range a.Settings {
			old, had := before[s.Key]
			cur := addons.Format(old)
			if !had {
				cur = s.DefaultText()
			}
			if cur != addons.Format(next[s.Key]) {
				changed = append(changed, s.Key)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		sort.Strings(changed)
		text, err := json.Marshal(next)
		if err != nil {
			return err
		}
		row.Key, row.Settings, row.UpdatedBy, row.UpdatedAt = a.Key, string(text), u.ID, now
		if err := store.SetAddon(ctx, q, row); err != nil {
			return err
		}
		if err := actorOf(c, req.RemoteAddr).emit(ctx, q, now, addonSettingsAction, 0, 0,
			map[string]any{"addon": a.Key, "settings": changed}); err != nil {
			return err
		}
		// A saved key is tied to the host the admin entered it for (DESIGN §8.1): a changed base URL removes
		// it in this transaction, with the same addon.key_clear event the clear call writes, so the key can
		// never be sent to a host it was not entered for and the change leaves a trace.
		if a.Network && slices.Contains(changed, addons.SettingBaseURL) {
			had, err := store.DeleteAddonSecret(ctx, q, a.Key)
			if err != nil {
				return err
			}
			if had {
				return actorOf(c, req.RemoteAddr).emit(ctx, q, now, addonKeyClearAction, 0, 0, map[string]any{"addon": a.Key})
			}
		}
		return nil
	})
}

// checkAddonSettings checks the form values of an add-on's settings against its schema and returns the
// values to store, one for each declared setting. A name the schema does not declare, a setting left out (a
// switch that is left out is off, since a form does not send an unticked box) and a value that fails its
// setting are invalid. The messages hold no typed text.
func checkAddonSettings(a addons.Addon, values map[string]string) (map[string]any, error) {
	declared := make(map[string]bool, len(a.Settings))
	for _, s := range a.Settings {
		declared[s.Key] = true
	}
	for name := range values {
		if !declared[name] {
			return nil, Invalid("add-on %s has a setting that is not declared", a.Key)
		}
	}
	next := make(map[string]any, len(a.Settings))
	for _, s := range a.Settings {
		raw, given := values[s.Key]
		if !given && s.Kind == addons.SettingBool {
			raw = "false"
		} else if !given {
			return nil, Invalid("%s is missing", s.Label)
		}
		v, err := s.Check(raw)
		if err != nil {
			return nil, Invalid("%s", err.Error())
		}
		next[s.Key] = v
	}
	if a.CheckValues != nil {
		if err := a.CheckValues(next); err != nil {
			return nil, Invalid("%s", err.Error())
		}
	}
	return next, nil
}

// checkAddonProjects checks that every project a SettingProjects value names exists (an archived one still
// does), so a typo or a name made up in a forged form is refused whole and never stored. The message names no
// project. It runs inside the transaction that saves the settings, so a project cannot vanish between the
// check and the write. next holds the checked values, in which a projects value is already canonical.
func checkAddonProjects(ctx context.Context, q store.Querier, a addons.Addon, next map[string]any) error {
	for _, s := range a.Settings {
		if s.Kind != addons.SettingProjects {
			continue
		}
		text, _ := next[s.Key].(string)
		for _, name := range addons.ProjectNames(text) {
			if _, err := store.GetProject(ctx, q, name); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return Invalid("%s names a project that does not exist", s.Label)
				}
				return err
			}
		}
	}
	return nil
}

// addonFor returns the registered add-on for a change: invalid for a key of the wrong form, refused while
// every add-on is forced off, and not_found for a key this build does not register. It runs inside the
// transaction, after the caller has been read again as an admin, so a caller who may not change add-ons
// learns nothing from the answer.
func (l *Local) addonFor(key string) (addons.Addon, error) {
	if !addons.ValidKey(key) {
		return addons.Addon{}, Invalid("an add-on key is lower-case letters and digits in hyphen-separated groups, at most %d characters", addons.MaxKeyLen)
	}
	if l.addonsOff {
		return addons.Addon{}, Refused("%s", msgAddonsForcedOff)
	}
	a, ok := l.addons.Get(key)
	if !ok {
		return a, NotFound("add-on %s is not built into this server", key)
	}
	return a, nil
}

// decodeAddonSettings reads the stored settings object of a row ("" is none). Numbers come back as float64.
func decodeAddonSettings(text string) (map[string]any, error) {
	out := map[string]any{}
	if text == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, err
	}
	return out, nil
}
