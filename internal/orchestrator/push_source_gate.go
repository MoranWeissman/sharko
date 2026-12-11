// Package orchestrator — the "can Sharko read this secret's source?" gate
// for enabling an addon on a v4 repo (gap walk C2, finding 1).
//
// Before this gate, the enable preview said every declared secret was
// checked, the dry run always answered "secrets_to_create": [], and a real
// enable opened its pull request even when the value behind a
// `required_for: install` secret did not exist in the secrets store. The
// addon then deployed with no Secret, and nobody was told.
//
// Now:
//
//   - the dry run lists every Secret Sharko would create on the target
//     cluster (names only — never a value), and
//   - an enable REFUSES, before any git write, when the value behind a
//     `required_for: install` secret with a push block cannot be read. The
//     refusal sentence names the addon, the Kubernetes Secret, the key and
//     the path in the secrets store — every one of them comes from the
//     catalog in Git. The value itself is read, thrown away at once, and
//     never logged or returned.
//
// A secret marked `required_for: runtime` is not read here: it stays a
// heads-up, exactly as before.
package orchestrator

import (
	"context"
	"fmt"
	"sort"

	"github.com/MoranWeissman/sharko/internal/catalog"
	"github.com/MoranWeissman/sharko/internal/credsafe"
	"github.com/MoranWeissman/sharko/internal/logging"
)

// PushSecretSourceFn returns the reader for the secrets store addon secrets
// are delivered from — the same store the secrets reconciler reads. It is
// called only when an addon really has a `required_for: install` secret to
// check. Return (nil, nil) when no secrets store is set up at all, and a
// non-nil error when one is set up but Sharko could not open it.
type PushSecretSourceFn func() (SecretValueFetcher, error)

// SetPushSecretSource wires the reader the enable gate uses to check that a
// `required_for: install` secret's value is really in the secrets store.
// Left unset, the gate treats it as "no secrets store is set up" and
// refuses such an enable — it never assumes the value is there.
func (o *Orchestrator) SetPushSecretSource(fn PushSecretSourceFn) {
	o.pushSecretSourceFn = fn
}

// PushSecretSourceMissingMessage is said when the value behind a
// `required_for: install` secret cannot be read from the secrets store.
// Names only, never a value.
func PushSecretSourceMissingMessage(addon, secretName, key, path string) string {
	return fmt.Sprintf(
		"%s needs the Kubernetes Secret %q to install, but Sharko cannot read its %q value from %q in your secrets store. No pull request was opened. Add the value to your secrets store, or set required_for: runtime on this secret in catalog.yaml if %s can start without it.",
		addon, secretName, key, path, addon)
}

// PushSecretSourceUnreadableMessage is said when the secrets store did not
// say the value is missing but the read still failed: the store is down,
// or it refused Sharko. Names only; the store's own words never.
func PushSecretSourceUnreadableMessage(addon, secretName, key, path string) string {
	return fmt.Sprintf(
		"%s needs the Kubernetes Secret %q to install, but Sharko could not read its %q value from %q in your secrets store. No pull request was opened. Check that the secrets store is up and that Sharko is allowed to read that path, then try again.",
		addon, secretName, key, path)
}

// PushSecretNoStoreMessage is said when a `required_for: install` secret
// has to be created but no secrets store is set up in Sharko.
func PushSecretNoStoreMessage(addon, secretName string) string {
	return fmt.Sprintf(
		"%s needs the Kubernetes Secret %q to install, but no secrets store is set up in Sharko, so Sharko cannot create it. No pull request was opened. Set up a secrets store in Settings, or set required_for: runtime on this secret in catalog.yaml if %s can start without it.",
		addon, secretName, addon)
}

// PushSecretStoreUnreachableMessage is said when a secrets store is set up
// but Sharko could not open it to check a `required_for: install` secret.
func PushSecretStoreUnreachableMessage(addon, secretName string) string {
	return fmt.Sprintf(
		"%s needs the Kubernetes Secret %q to install, but Sharko could not open your secrets store to check its value. No pull request was opened. Check the secrets store in Settings, then try again.",
		addon, secretName)
}

// PushSecretToCreateLine is one line of a dry run's secrets_to_create list.
func PushSecretToCreateLine(secretName, namespace, cluster string) string {
	return fmt.Sprintf("%s in namespace %s on cluster %s", secretName, namespace, cluster)
}

// v4PushSecretsToCreate lists, for a dry run, every Kubernetes Secret Sharko
// would create on the cluster for this addon: one line per requirement with
// a complete push block, runtime ones included (the reconciler pushes those
// too). Never nil, so the JSON stays [] rather than null.
func v4PushSecretsToCreate(addon catalog.CatalogAddon, cluster string) []string {
	out := []string{}
	for _, sr := range addon.Secrets {
		ref, ok := sr.PushDefinition()
		if !ok {
			continue
		}
		out = append(out, PushSecretToCreateLine(ref.SecretName, ref.Namespace, cluster))
	}
	return out
}

// v4PushSourceProblems checks that every `required_for: install` secret
// with a push block can have each of its values read from the secrets
// store. Returns one plain-English problem per secret that cannot be
// delivered (the first unreadable key names it); nil when all is well.
func (o *Orchestrator) v4PushSourceProblems(ctx context.Context, addon catalog.CatalogAddon) []string {
	log := logging.LoggerFromContext(ctx)

	var (
		problems []string
		reader   SecretValueFetcher
		readerOK bool // the store was asked for already
		storeErr error
	)
	for _, sr := range addon.Secrets {
		if sr.EffectiveRequiredFor() != catalog.SecretRequiredForInstall {
			continue
		}
		ref, ok := sr.PushDefinition()
		if !ok {
			continue
		}
		if !readerOK {
			readerOK = true
			if o.pushSecretSourceFn != nil {
				reader, storeErr = o.pushSecretSourceFn()
			}
		}
		if storeErr != nil {
			problems = append(problems, PushSecretStoreUnreachableMessage(addon.Name, ref.SecretName))
			continue
		}
		if reader == nil {
			problems = append(problems, PushSecretNoStoreMessage(addon.Name, ref.SecretName))
			continue
		}

		keys := make([]string, 0, len(ref.Keys))
		for k := range ref.Keys {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			path := ref.Keys[key]
			// The value is thrown away at once: this gate only needs to
			// know it can be read.
			_, err := reader.GetSecretValue(ctx, path)
			if err != nil {
				// No error text in the log on purpose — same positional
				// rule as createAddonSecrets: whatever reaches here came
				// from the secrets store, and its words stay there.
				log.Warn("[secrets] enable refused: cannot read a secret the addon needs to install",
					"step", "check-secret-source",
					"addon", addon.Name, "secret", ref.SecretName, "key", key, "path", path)
				// Only a value the store says is not there gets "add the
				// value". A store that is down or refuses Sharko gets
				// "check the store and Sharko's access" — the value may
				// well be there. Decided by marker (credsafe.IsNotFound),
				// never by the error's words.
				if credsafe.IsNotFound(err) {
					problems = append(problems, PushSecretSourceMissingMessage(addon.Name, ref.SecretName, key, path))
				} else {
					problems = append(problems, PushSecretSourceUnreadableMessage(addon.Name, ref.SecretName, key, path))
				}
				break
			}
		}
	}
	return problems
}

// v4SecretDeliveryProblems runs, in order, the two checks that stand
// between "enable" and an addon that comes up without the Secret it needs:
// can Sharko reach the cluster to push it, and can Sharko read its value.
// The second is skipped when the first already refused.
func (o *Orchestrator) v4SecretDeliveryProblems(ctx context.Context, addon catalog.CatalogAddon, cluster string) []string {
	if problems := o.v4PushCredentialProblems(ctx, addon, cluster); len(problems) > 0 {
		return problems
	}
	return o.v4PushSourceProblems(ctx, addon)
}
