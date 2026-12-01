import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import { DryRunPreview, PREVIEW_LEFT_OUT_SENTENCE } from '@/components/AddAddonFlow';

// LO-13: the Preview hides password-like values and leaves out comments. The
// screen now says so in one line under the heading.
describe('DryRunPreview left-out line', () => {
  it('says word for word what the preview leaves out', () => {
    render(<DryRunPreview result={{ pr_title: 'sharko: add reloader to the catalog', files_to_write: [] }} />);
    expect(PREVIEW_LEFT_OUT_SENTENCE).toBe(
      'Comments are left out and password-like values are hidden in this preview.',
    );
    expect(screen.getByTestId('preview-left-out')).toHaveTextContent(
      'Comments are left out and password-like values are hidden in this preview.',
    );
  });
});
