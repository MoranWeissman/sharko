import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import { ConfigOverridesPanel, CONFIG_OVERRIDES_EDIT_SENTENCE } from '@/views/ClusterDetail';

// LO-12: the screen with the per-cluster values says where to change them.
const noop = () => {};

describe('ConfigOverridesPanel edit hint', () => {
  it('says word for word where to change the values, with no overrides', () => {
    render(
      <ConfigOverridesPanel
        data={{
          cluster_name: 'c1',
          addon_diffs: [{ addon_name: 'reloader', has_overrides: false, global_values: '', cluster_values: '# c\n' }],
        } as never}
        loading={false}
        error={null}
        onRetry={noop}
      />,
    );
    expect(CONFIG_OVERRIDES_EDIT_SENTENCE).toBe('To change these values, edit the cluster files in your Git repo.');
    expect(screen.getByTestId('config-overrides-edit-hint')).toHaveTextContent(
      'To change these values, edit the cluster files in your Git repo.',
    );
    expect(screen.queryByText('Custom overrides')).not.toBeInTheDocument();
  });

  it('says it with overrides too', () => {
    render(
      <ConfigOverridesPanel
        data={{
          cluster_name: 'c1',
          addon_diffs: [{ addon_name: 'reloader', has_overrides: true, global_values: 'a: 1\n', cluster_values: 'a: 2\n' }],
        } as never}
        loading={false}
        error={null}
        onRetry={noop}
      />,
    );
    expect(screen.getByTestId('config-overrides-edit-hint')).toBeInTheDocument();
    expect(screen.getByText('Custom overrides')).toBeInTheDocument();
  });
});
