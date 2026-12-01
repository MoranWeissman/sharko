import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { TakeoverDialog, DropLegacyLabelsDialog, takeoverPRLinkText, showsWhatToDo } from '@/components/TakeoverDialog';
import type { TakeoverReport, DropLegacyLabelsResponse } from '@/services/models';

const mockPreflight = vi.fn();
const mockTakeover = vi.fn();
const mockDropLabels = vi.fn();

vi.mock('@/services/api', () => ({
  takeoverPreflight: (...args: unknown[]) => mockPreflight(...args),
  takeoverCluster: (...args: unknown[]) => mockTakeover(...args),
  dropLegacyLabels: (...args: unknown[]) => mockDropLabels(...args),
}));

// v4 Wave 2, Epic 6. The dialog's job is to make sure nobody reaches the
// button without having been shown what it will do, so these tests are
// mostly about what is NOT clickable and when.

const okReport: TakeoverReport = {
  cluster: 'prod-eu',
  ready: true,
  needs_acknowledgement: false,
  summary: 'prod-eu is ready to take over — every check came back clean.',
  server: 'https://prod-eu.example.org',
  findings: [
    {
      id: 'secret-owner',
      title: "Who owns this cluster's connection today",
      status: 'ok',
      detail: 'Nobody has claimed the connection for "prod-eu".',
      what_it_means: 'No other tool says it owns this connection, so Sharko can take it over cleanly.',
      what_to_do: 'Nothing to do.',
    },
    {
      id: 'appset-deletion-safety',
      title: 'What happens if this cluster stops matching an ApplicationSet',
      status: 'ok',
      detail: 'There are no ApplicationSets in the argocd namespace.',
      what_it_means: 'Changing labels on this cluster cannot delete anything.',
      what_to_do: 'Nothing to do.',
    },
    {
      id: 'cluster-applications',
      title: 'What is running on this cluster right now',
      status: 'ok',
      detail: 'No ArgoCD Applications are pointed at this cluster.',
      what_it_means: 'Nothing is being deployed here today.',
      what_to_do: 'Nothing to do.',
    },
    {
      id: 'name-collision',
      title: 'Whether the name is already taken',
      status: 'ok',
      detail: 'Sharko has no cluster called "prod-eu" yet.',
      what_it_means: 'The name is free.',
      what_to_do: 'Nothing to do.',
    },
  ],
};

const blockedReport: TakeoverReport = {
  ...okReport,
  ready: false,
  summary: 'prod-eu is not ready to take over yet: 1 thing to fix first.',
  findings: okReport.findings.map((f) =>
    f.id === 'name-collision'
      ? {
          ...f,
          status: 'blocked' as const,
          detail: 'Sharko already has a different cluster called "prod-eu".',
          what_it_means: 'Two clusters cannot share a name.',
          what_to_do: 'Rename one of them, then run this check again and it will go green.',
        }
      : f,
  ),
};

const warningReport: TakeoverReport = {
  ...okReport,
  needs_acknowledgement: true,
  summary: 'prod-eu can be taken over, but there is 1 thing to read and agree to first.',
  legacy_labels: { env: 'prod', team: 'platform' },
  legacy_labels_selected_by: { env: ['legacy-addons'] },
  findings: okReport.findings.map((f) =>
    f.id === 'appset-deletion-safety'
      ? {
          ...f,
          status: 'warning' as const,
          detail: '1 ApplicationSet would delete what it installed: legacy-addons.',
          what_it_means: 'Taking over does not change any labels by itself, so nothing is deleted today.',
          what_to_do: 'Set it to keep its resources before you drop this cluster’s old labels.',
          application_sets: ['legacy-addons'],
        }
      : f,
  ),
};

beforeEach(() => {
  vi.clearAllMocks();
});

describe('TakeoverDialog', () => {
  it('shows all four checks with their plain-English meaning', async () => {
    mockPreflight.mockResolvedValue(okReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-findings')).toBeInTheDocument());
    for (const id of ['secret-owner', 'appset-deletion-safety', 'cluster-applications', 'name-collision']) {
      expect(screen.getByTestId(`takeover-finding-${id}`)).toBeInTheDocument();
    }
    expect(screen.getByTestId('takeover-summary')).toHaveTextContent('ready to take over');
    expect(
      screen.getByText('No other tool says it owns this connection, so Sharko can take it over cleanly.'),
    ).toBeInTheDocument();
  });

  // I2-B: a green check can still ask something of the person. The line
  // is hidden only when it says exactly "Nothing to do."
  it('shows "What to do" on a green check that still asks something, and hides it when there is nothing to do', async () => {
    const finishReport: TakeoverReport = {
      ...okReport,
      findings: okReport.findings.map((f) => {
        if (f.id === 'name-collision') {
          return { ...f, what_to_do: 'Nothing to do. Go ahead and take it over again to finish.' };
        }
        if (f.id === 'cluster-applications') {
          return { ...f, what_to_do: 'Read the list and make sure you recognise everything on it.' };
        }
        return f;
      }),
    };
    mockPreflight.mockResolvedValue(finishReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-findings')).toBeInTheDocument());

    expect(screen.getByTestId('takeover-todo-name-collision').textContent).toBe(
      'What to do: Nothing to do. Go ahead and take it over again to finish.',
    );
    expect(screen.getByTestId('takeover-todo-cluster-applications').textContent).toBe(
      'What to do: Read the list and make sure you recognise everything on it.',
    );
    expect(screen.queryByTestId('takeover-todo-secret-owner')).toBeNull();
    expect(screen.queryByTestId('takeover-todo-appset-deletion-safety')).toBeNull();
  });

  it('showsWhatToDo: always for a check that is not green, and for a green one only when it asks something', () => {
    const base = okReport.findings[0];
    expect(showsWhatToDo({ ...base, status: 'ok', what_to_do: 'Nothing to do.' })).toBe(false);
    expect(showsWhatToDo({ ...base, status: 'ok', what_to_do: '' })).toBe(false);
    expect(showsWhatToDo({ ...base, status: 'ok', what_to_do: 'Nothing to do. Go ahead and take it over again to finish.' })).toBe(true);
    expect(showsWhatToDo({ ...base, status: 'warning', what_to_do: 'Nothing to do.' })).toBe(true);
    expect(showsWhatToDo({ ...base, status: 'blocked', what_to_do: 'Rename one of them.' })).toBe(true);
  });

  it('hides the button entirely when a check is blocking, and shows what to do', async () => {
    mockPreflight.mockResolvedValue(blockedReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-finding-name-collision')).toBeInTheDocument());
    expect(screen.queryByTestId('takeover-confirm')).not.toBeInTheDocument();
    expect(screen.getByTestId('takeover-todo-name-collision')).toHaveTextContent('run this check again');
  });

  // Task #150: a rival Secret manager is a BLOCKED finding from the server.
  // The dialog must treat it like every block — no confirm button in the
  // DOM, no acknowledge checkbox to wave it through — and show the server's
  // stop-the-old-manager path.
  it('a rival connection owner blocks: no confirm, no acknowledge checkbox, the way through is shown', async () => {
    const rivalBlockedReport: TakeoverReport = {
      ...okReport,
      ready: false,
      summary: 'prod-eu is not ready to take over yet: 1 thing to fix first.',
      findings: okReport.findings.map((f) =>
        f.id === 'secret-owner'
          ? {
              ...f,
              status: 'blocked' as const,
              detail: 'The connection is marked as owned by "terraform".',
              what_it_means:
                'Something called "terraform" wrote this connection and can write it again.',
              what_to_do:
                'Stop or retire whatever "terraform" is, remove its ownership marker, then run this check again.',
            }
          : f,
      ),
    };
    mockPreflight.mockResolvedValue(rivalBlockedReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-finding-secret-owner')).toBeInTheDocument());
    expect(screen.getByTestId('takeover-finding-secret-owner')).toHaveAttribute('data-status', 'blocked');
    expect(screen.queryByTestId('takeover-confirm')).not.toBeInTheDocument();
    expect(screen.queryByTestId('takeover-acknowledge')).not.toBeInTheDocument();
    expect(screen.getByTestId('takeover-todo-secret-owner')).toHaveTextContent('run this check again');
    expect(screen.getAllByText(/terraform/).length).toBeGreaterThan(0);
  });

  it('re-runs the checks in place, so a fix shows up as green', async () => {
    mockPreflight.mockResolvedValueOnce(blockedReport).mockResolvedValueOnce(okReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.queryByTestId('takeover-confirm')).not.toBeInTheDocument());
    await userEvent.click(screen.getByTestId('takeover-recheck'));

    await waitFor(() =>
      expect(screen.getByTestId('takeover-finding-name-collision')).toHaveAttribute('data-status', 'ok'),
    );
    expect(screen.getByTestId('takeover-confirm')).toBeEnabled();
    expect(mockPreflight).toHaveBeenCalledTimes(2);
  });

  it('will not let you go ahead on a warning until you say you have read it', async () => {
    mockPreflight.mockResolvedValue(warningReport);
    mockTakeover.mockResolvedValue({ cluster: 'prod-eu', status: 'success', secret_swapped: true, message: 'done' });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeInTheDocument());
    expect(screen.getByTestId('takeover-confirm')).toBeDisabled();

    await userEvent.click(screen.getByTestId('takeover-acknowledge'));
    expect(screen.getByTestId('takeover-confirm')).toBeEnabled();

    await userEvent.click(screen.getByTestId('takeover-confirm'));
    await waitFor(() => expect(mockTakeover).toHaveBeenCalled());
    // The payload names the warnings that were on screen, by id — not a
    // blanket flag that would also cover a warning nobody saw.
    expect(mockTakeover).toHaveBeenCalledWith('prod-eu', {
      yes: true,
      acknowledged_findings: ['appset-deletion-safety'],
      preserve_legacy_labels: true,
    });
  });

  it('lists the labels being carried over, and who picks clusters using them, before the confirm', async () => {
    mockPreflight.mockResolvedValue(warningReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-carried-labels')).toBeInTheDocument());
    expect(screen.getByTestId('takeover-carried-label-env')).toHaveTextContent('env: prod');
    expect(screen.getByTestId('takeover-carried-label-env')).toHaveTextContent('legacy-addons');
    expect(screen.getByTestId('takeover-carried-label-team')).toHaveTextContent(
      'Nothing Sharko can see picks clusters using this one',
    );
  });

  it('keeps the labels by default and sends preserve=false only when unticked', async () => {
    mockPreflight.mockResolvedValue({ ...warningReport, needs_acknowledgement: false });
    mockTakeover.mockResolvedValue({ cluster: 'prod-eu', status: 'success', secret_swapped: true, message: 'done' });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-preserve')).toBeChecked());
    await userEvent.click(screen.getByTestId('takeover-preserve'));
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    await waitFor(() => expect(mockTakeover).toHaveBeenCalled());
    expect(mockTakeover.mock.calls[0][1]).toMatchObject({ preserve_legacy_labels: false });
  });

  // v4.0.4 review fix: a "partial" reply (PR opened, swap failed) was shown
  // in the green success box.
  //
  // LO L2: the fixture is the server's real answer now. Since MF-LAST 3 the
  // 207 message is built by TakeoverSwapFailedMessage
  // (internal/api/clusters_takeover.go): a fixed start, a sentence picked
  // from the kind of Kubernetes failure, and a fixed end — never Kubernetes'
  // own words after a colon. This is the Forbidden case, word for word as
  // TestTakeoverSwapFailedMessage_ExactSentences pins it in Go. The dialog
  // shows the message as sent, so the test pins the whole sentence.
  const swapFailedMessage =
    "The Git side of taking over prod-eu is done, but Sharko could not take ownership of its ArgoCD connection. Kubernetes did not let Sharko change the cluster's ArgoCD connection. Check that Sharko is allowed to update Secrets in the ArgoCD namespace. Nothing was deleted. Fix the problem and run the takeover again — it is safe to repeat.";

  it('shows a partial takeover as a warning, not as a success', async () => {
    mockPreflight.mockResolvedValue({ ...warningReport, needs_acknowledgement: false });
    mockTakeover.mockResolvedValue({
      cluster: 'prod-eu', status: 'partial', secret_swapped: false,
      message: swapFailedMessage,
    });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    const box = await screen.findByTestId('takeover-result-message');
    expect(box).toHaveAttribute('role', 'alert');
    expect(box.className).not.toMatch(/green/);
    expect(box.textContent).toBe(swapFailedMessage);
    // The old answer put the error after a colon. The server no longer sends it.
    expect(box.textContent).not.toContain('ArgoCD connection:');
    expect(box.textContent).not.toContain('the connection could not be updated');
  });

  // EP3 dry run round R: take over now opens a pull request and waits for
  // it. While it is open, nothing on the connection has changed, so the
  // window must say a pull request is waiting — never "done" or "taken
  // over". This is the server's real answer shape (clusters_takeover.go,
  // takeoverWaitingMessage).
  const waitingResponse = {
    cluster: 'prod-eu',
    status: 'success',
    secret_swapped: false,
    waiting_for_merge: true,
    git: { pr_url: 'https://github.com/example/fleet/pull/12', pr_id: 12, branch: 'sharko/takeover-prod-eu', merged: false },
    message:
      "Pull request #12 is open: https://github.com/example/fleet/pull/12. When it is merged, Sharko takes ownership of prod-eu's ArgoCD connection. If it is closed without merging, Sharko changes nothing on the connection.",
  };

  it('while the pull request is open, says it is waiting for the merge, with the link, and never says done', async () => {
    mockPreflight.mockResolvedValue(okReport);
    mockTakeover.mockResolvedValue(waitingResponse);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    expect(await screen.findByTestId('takeover-waiting')).toHaveTextContent(/^Pull request opened, waiting for merge$/);
    const box = screen.getByTestId('takeover-result-message');
    expect(box.className).not.toMatch(/green/);
    expect(box).toHaveTextContent(waitingResponse.message);
    const link = screen.getByTestId('takeover-pr-link');
    expect(link).toHaveAttribute('href', 'https://github.com/example/fleet/pull/12');
    expect(link).toHaveTextContent(/^View pull request #12$/);
    const result = screen.getByTestId('takeover-result');
    expect(result).not.toHaveTextContent(/taken over/i);
    expect(result).not.toHaveTextContent(/Sharko now owns/i);
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull();
    expect(screen.getByTestId('takeover-close')).toHaveTextContent(/^Close$/);
  });

  it('a second take over that finds the pull request already open still says it is waiting', async () => {
    mockPreflight.mockResolvedValue(okReport);
    mockTakeover.mockResolvedValue({
      ...waitingResponse,
      already_waiting: true,
      message:
        'Taking over prod-eu is already waiting in pull request #12: https://github.com/example/fleet/pull/12. Sharko did not open a second one. Merge it to finish.',
    });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    expect(await screen.findByTestId('takeover-waiting')).toHaveTextContent('Pull request opened, waiting for merge');
    expect(screen.getByTestId('takeover-result-message').className).not.toMatch(/green/);
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull();
  });

  // EP3 round S shared contract: when Sharko could not merge the pull
  // request on its own, the server answers 207 with waiting_for_merge,
  // merge_error and the pull request at the top level (pr_number, pr_url).
  const mergeFailedResponse = {
    cluster: 'prod-eu',
    status: 'success',
    secret_swapped: false,
    waiting_for_merge: true,
    pr_number: 12,
    pr_url: 'https://github.com/example/fleet/pull/12',
    // The real 207 also carries git (clusters_takeover.go sets resp.Git).
    git: { pr_url: 'https://github.com/example/fleet/pull/12', pr_id: 12, branch: 'sharko/takeover-prod-eu', merged: false },
    merge_error:
      'Sharko could not merge the pull request on its own. Nothing on the connection has changed. Merge the pull request yourself to finish the take over, or close it to leave things as they are.',
    message:
      "Pull request #12 is open: https://github.com/example/fleet/pull/12. When it is merged, Sharko takes ownership of prod-eu's ArgoCD connection. If it is closed without merging, Sharko changes nothing on the connection.",
  };

  it('round S: a failed auto-merge shows as waiting, amber, with the merge line and the link', async () => {
    mockPreflight.mockResolvedValue(okReport);
    mockTakeover.mockResolvedValue(mergeFailedResponse);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    expect(await screen.findByTestId('takeover-waiting')).toHaveTextContent(/^Pull request opened, waiting for merge$/);
    const line = screen.getByTestId('takeover-merge-error');
    expect(line).toHaveTextContent(mergeFailedResponse.merge_error);
    expect(line.className).toMatch(/amber/);
    const link = screen.getByTestId('takeover-pr-link');
    expect(link).toHaveAttribute('href', 'https://github.com/example/fleet/pull/12');
    expect(link).toHaveTextContent(/^View pull request #12$/);
    expect(screen.getByTestId('takeover-result-message').className).not.toMatch(/green/);
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull();
  });

  it('round S: a waiting answer with no pull request number never says #0', async () => {
    mockPreflight.mockResolvedValue(okReport);
    // With no number the server leaves out pr_number and git.pr_id both.
    const { pr_number: _n, git, ...rest } = mergeFailedResponse;
    void _n;
    const { pr_id: _id, ...gitNoNumber } = git;
    void _id;
    mockTakeover.mockResolvedValue({ ...rest, git: gitNoNumber });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    const link = await screen.findByTestId('takeover-pr-link');
    expect(link).toHaveTextContent(/^View pull request$/);
    expect(screen.getByTestId('takeover-result')).not.toHaveTextContent('#0');
  });

  it('round S: takeoverPRLinkText leaves the number out when it is not known', () => {
    expect(takeoverPRLinkText(12)).toBe('View pull request #12');
    expect(takeoverPRLinkText(0)).toBe('View pull request');
    expect(takeoverPRLinkText(undefined)).toBe('View pull request');
  });

  it('round S: an open adopt pull request (409 other_pr_open) shows the sentence and its link', async () => {
    mockPreflight.mockResolvedValue(okReport);
    const sentence = 'A pull request to adopt prod-eu is already open. Merge or close it first.';
    const err = Object.assign(new Error(sentence), {
      status: 409,
      code: 'other_pr_open',
      body: { error: sentence, code: 'other_pr_open', pr_number: 7, pr_url: 'https://github.com/example/fleet/pull/7' },
    });
    mockTakeover.mockRejectedValue(err);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    expect(await screen.findByTestId('takeover-error')).toHaveTextContent(sentence);
    const link = screen.getByTestId('takeover-error-pr-link');
    expect(link).toHaveAttribute('href', 'https://github.com/example/fleet/pull/7');
    expect(link).toHaveTextContent(/^View pull request #7$/);
  });

  it('a finished take over (pull request merged) still shows green and Done', async () => {
    mockPreflight.mockResolvedValue(okReport);
    mockTakeover.mockResolvedValue({
      cluster: 'prod-eu', status: 'success', secret_swapped: true,
      git: { pr_url: 'https://github.com/example/fleet/pull/12', pr_id: 12, merged: true },
      message: "Sharko now owns prod-eu's ArgoCD connection. It kept the same name and the same address, and nothing was deleted.",
    });
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(screen.getByTestId('takeover-confirm')).toBeEnabled());
    await userEvent.click(screen.getByTestId('takeover-confirm'));

    await screen.findByTestId('takeover-result');
    expect(screen.queryByTestId('takeover-waiting')).toBeNull();
    expect(screen.getByTestId('takeover-result-message').className).toMatch(/green/);
    expect(screen.getByTestId('takeover-close')).toHaveTextContent(/^Done$/);
  });

  it('never calls the takeover just by being opened', async () => {
    mockPreflight.mockResolvedValue(okReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);
    await waitFor(() => expect(mockPreflight).toHaveBeenCalled());
    expect(mockTakeover).not.toHaveBeenCalled();
  });

  it('surfaces a failed check run instead of showing a button', async () => {
    mockPreflight.mockRejectedValue(new Error('argocd unreachable'));
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-error')).toHaveTextContent('argocd unreachable'));
    expect(screen.queryByTestId('takeover-confirm')).not.toBeInTheDocument();
  });

  // v4-wave2 review fix — a failed initial preflight fetch must offer a
  // way back in, not strand the user on a dead error box.
  it('a failed initial preflight fetch gets a Retry button that re-runs the check', async () => {
    mockPreflight.mockRejectedValueOnce(new Error('argocd unreachable')).mockResolvedValueOnce(okReport);
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-error')).toBeInTheDocument());
    const retryBtn = screen.getByTestId('takeover-retry');
    await userEvent.click(retryBtn);

    await waitFor(() => expect(screen.getByTestId('takeover-summary')).toHaveTextContent('ready to take over'));
    expect(mockPreflight).toHaveBeenCalledTimes(2);
  });

  it('disables "Check again" while a check is already in flight', async () => {
    let resolveSecond: (v: TakeoverReport) => void = () => {};
    mockPreflight
      .mockResolvedValueOnce(blockedReport)
      .mockReturnValueOnce(new Promise((resolve) => { resolveSecond = resolve; }));
    render(<TakeoverDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('takeover-recheck')).toBeInTheDocument());
    const recheckBtn = screen.getByTestId('takeover-recheck');
    expect(recheckBtn).not.toBeDisabled();

    await userEvent.click(recheckBtn);
    // The report-driven view unmounts while loading (report is still the
    // stale one and the spinner takes over), so re-querying confirms the
    // recheck button is gone rather than clickable again mid-flight.
    expect(screen.queryByTestId('takeover-recheck')).not.toBeInTheDocument();

    resolveSecond(okReport);
    await waitFor(() => expect(screen.getByTestId('takeover-recheck')).not.toBeDisabled());
    expect(mockPreflight).toHaveBeenCalledTimes(2);
  });
});

describe('DropLegacyLabelsDialog', () => {
  const planWithWarning: DropLegacyLabelsResponse = {
    cluster: 'prod-eu',
    status: 'planned',
    removed: ['env', 'team'],
    warnings: [
      'The ApplicationSet "legacy-addons" picks clusters using env. Remove that label and this cluster stops matching it — it uses the default behaviour, which deletes the Application and everything that Application installed.',
    ],
    warning_ids: ['appset:legacy-addons'],
    message: 'Plan: remove 2 label(s) from prod-eu’s connection — env and team. Nothing has been changed.',
  };

  it('opens on a dry run, so nothing is removed by looking', async () => {
    mockDropLabels.mockResolvedValue(planWithWarning);
    render(<DropLegacyLabelsDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(mockDropLabels).toHaveBeenCalledWith('prod-eu', { dry_run: true }));
  });

  it('warns by name about anything that still picks clusters using the labels, and gates on it', async () => {
    mockDropLabels.mockResolvedValue(planWithWarning);
    render(<DropLegacyLabelsDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('drop-labels-warnings')).toBeInTheDocument());
    expect(screen.getByTestId('drop-labels-warnings')).toHaveTextContent('legacy-addons');
    expect(screen.getByTestId('drop-labels-confirm')).toBeDisabled();

    await userEvent.click(screen.getByTestId('drop-labels-acknowledge'));
    expect(screen.getByTestId('drop-labels-confirm')).toBeEnabled();

    mockDropLabels.mockResolvedValueOnce({
      ...planWithWarning,
      status: 'success',
      message: 'Removed 2 label(s).',
    });
    await userEvent.click(screen.getByTestId('drop-labels-confirm'));

    await waitFor(() => expect(screen.getByTestId('drop-labels-result')).toBeInTheDocument());
    expect(mockDropLabels).toHaveBeenLastCalledWith('prod-eu', {
      yes: true,
      labels: ['env', 'team'],
      acknowledged_findings: ['appset:legacy-addons'],
    });
  });

  it('offers no button when there is nothing left to remove', async () => {
    mockDropLabels.mockResolvedValue({
      cluster: 'prod-eu',
      status: 'success',
      message: 'There are no carried-over labels left on prod-eu’s connection — there is nothing to remove.',
    } as DropLegacyLabelsResponse);
    render(<DropLegacyLabelsDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByText(/nothing to remove/)).toBeInTheDocument());
    expect(screen.queryByTestId('drop-labels-confirm')).not.toBeInTheDocument();
  });

  // v4-wave2 review fix — a failed initial dry-run fetch gets a Retry
  // button rather than stranding the user on a dead error box.
  it('a failed initial dry-run fetch gets a Retry button that re-runs it', async () => {
    mockDropLabels
      .mockRejectedValueOnce(new Error('argocd unreachable'))
      .mockResolvedValueOnce(planWithWarning);
    render(<DropLegacyLabelsDialog clusterName="prod-eu" open onClose={() => {}} />);

    await waitFor(() => expect(screen.getByTestId('drop-labels-error')).toBeInTheDocument());
    await userEvent.click(screen.getByTestId('drop-labels-retry'));

    await waitFor(() => expect(screen.getByTestId('drop-labels-warnings')).toBeInTheDocument());
    expect(mockDropLabels).toHaveBeenCalledTimes(2);
  });
});
