import { describe, it, expect } from 'vitest';
import {
  EVENT_LABELS,
  MAPPED_EVENT_COUNT,
  actionSentence,
  deSnakeCase,
  eventPhrase,
  parseResource,
  RESULT_OPTIONS,
  resultLabel,
} from '@/views/audit/auditLabels';

describe('auditLabels', () => {
  // LO-24: Sharko deletes the first-password Secret after the change.
  it('names the first-password Secret rows in plain words', () => {
    expect(eventPhrase('initial_admin_secret_deleted')).toBe('deleted the Secret with the first admin password');
    expect(eventPhrase('initial_admin_secret_delete_failed')).toBe('could not delete the Secret with the first admin password');
    expect(actionSentence({ user: 'sharko', event: 'initial_admin_secret_deleted' })).not.toMatch(/Initial admin secret/);
  });

  it('maps a known event code to its friendly phrase', () => {
    expect(EVENT_LABELS['addon_enabled_on_cluster']).toBe('enabled an addon on a cluster');
    expect(eventPhrase('cluster_registered')).toBe('registered a cluster');
  });

  it('says a previewed cluster change changed nothing (LO-34)', () => {
    expect(eventPhrase('cluster_register_checked')).toBe('previewed registering a cluster (nothing changed)');
    expect(eventPhrase('cluster_remove_checked')).toBe('previewed removing a cluster (nothing changed)');
    expect(eventPhrase('cluster_update_checked')).toBe('previewed changing a cluster (nothing changed)');
  });

  it('says a previewed un-adopt changed nothing (PRE-CL-3)', () => {
    expect(eventPhrase('cluster_unadopt_checked')).toBe('previewed un-adopting a cluster (nothing changed)');
    expect(eventPhrase('cluster_unadopt_checked')).not.toBe(eventPhrase('cluster_unadopted'));
  });

  it('says every previewed change changed nothing (SERVER-8) and names the credentials test (PRE-SV-10)', () => {
    const checked = [
      'addon_add_checked', 'addon_remove_checked', 'addon_configure_checked', 'addon_upgrade_checked',
      'addon_enable_checked', 'addon_disable_checked', 'default_addons_checked',
      'catalog_addon_edit_checked', 'catalog_addon_remove_checked', 'cluster_takeover_checked',
      'cluster_legacy_labels_drop_checked', 'engine_pin_upgrade_checked', 'repo_migration_checked',
      'cluster_addon_values_edit_checked',
    ];
    for (const code of checked) {
      expect(eventPhrase(code)).toMatch(/^previewed .* \(nothing changed\)$/);
    }
    expect(eventPhrase('credentials_tested')).toBe('tested the Git and ArgoCD credentials (nothing changed)');
    expect(eventPhrase('credentials_tested')).not.toBe('credentials tested');
  });

  it('de-snake-cases an unknown code (never blank)', () => {
    expect(eventPhrase('addon_enabled_on_cluster_extra')).toBe('Addon enabled on cluster extra');
    expect(deSnakeCase('mystery_thing_happened')).toBe('Mystery thing happened');
    expect(deSnakeCase('cluster.test')).toBe('Cluster test');
    expect(eventPhrase('weird_unmapped_code')).not.toBe('');
  });

  it('never returns blank, even for empty/undefined input', () => {
    expect(eventPhrase('')).toBe('Performed an action');
    expect(eventPhrase(undefined)).toBe('Performed an action');
  });

  it('parses cluster/addon resources into a readable target', () => {
    expect(parseResource('cluster:prod-eu addon:cert-manager')).toBe('cert-manager on prod-eu');
    expect(parseResource('addon:cert-manager')).toBe('cert-manager');
    expect(parseResource('cluster:prod-eu')).toBe('prod-eu');
    expect(parseResource('clusters:3')).toBe('3 clusters');
    expect(parseResource('just-a-name')).toBe('just-a-name');
    expect(parseResource('')).toBe('');
  });

  it('composes a full action sentence', () => {
    expect(
      actionSentence({ user: 'alice', event: 'addon_enabled_on_cluster', resource: 'cluster:prod-eu addon:cert-manager' }),
    ).toBe('alice enabled an addon on a cluster — cert-manager on prod-eu');
    // anonymous → "Someone"
    expect(actionSentence({ user: 'anonymous', event: 'login' })).toBe('Someone signed in');
  });

  it('exposes exactly the real result values', () => {
    expect(RESULT_OPTIONS.map((o) => o.value)).toEqual(['', 'success', 'partial', 'rejected', 'failure']);
    expect(resultLabel('rejected')).toBe('Rejected');
    expect(resultLabel(undefined)).toBe('—');
  });

  it('maps each result to a plain-English word (V2-cleanup-85.3)', () => {
    expect(resultLabel('success')).toBe('Succeeded');
    expect(resultLabel('partial')).toBe('Partly done');
    expect(resultLabel('failure')).toBe('Failed');
    expect(resultLabel('rejected')).toBe('Rejected');
    // Legacy value still buffered from before 85.2 — grouped with Failed.
    expect(resultLabel('error')).toBe('Failed');
  });

  it('matches the plain-English words in the Result filter options', () => {
    expect(RESULT_OPTIONS.map((o) => o.label)).toEqual([
      'All results',
      'Succeeded',
      'Partly done',
      'Rejected',
      'Failed',
    ]);
  });

  it('maps a meaningful number of event codes', () => {
    expect(MAPPED_EVENT_COUNT).toBeGreaterThanOrEqual(50);
  });
});
