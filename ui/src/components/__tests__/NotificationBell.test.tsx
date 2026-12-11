import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, waitFor, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import {
  NotificationBell,
  BELL_POLL_MS,
  BELL_POLL_PROBLEM_OPEN_MS,
  SETTINGS_CONNECTION_ACTION_LABEL,
  CLUSTER_CONNECTIONS_ACTION_LABEL,
  CLUSTERS_ACTION_LABEL,
} from '@/components/NotificationBell';
import { NOTIFICATION_CODES } from '@/generated/notification-codes';

// connhealth-2: the bell renders connection-health alerts (NotificationType
// `connection`, written by the Story 1 backend poller) and, when clicked,
// navigates to Settings → Connection.
//
// S4 (maintainer's live finding, 2026-08-02): opening the bell now marks
// everything read by itself — the red counter clears the moment the popover
// opens, and the old "Mark all as read" button is gone because it's
// redundant.

const mockNavigate = vi.fn();
vi.mock('react-router-dom', async () => {
  const actual = await vi.importActual<typeof import('react-router-dom')>(
    'react-router-dom',
  );
  return {
    ...actual,
    useNavigate: () => mockNavigate,
  };
});

const getNotifications = vi.fn();
const markAllNotificationsRead = vi.fn();
const markNotificationRead = vi.fn();
vi.mock('@/services/api', () => ({
  api: {
    getNotifications: () => getNotifications(),
    markAllNotificationsRead: () => markAllNotificationsRead(),
    markNotificationRead: (id: string) => markNotificationRead(id),
  },
}));

let mockRole: string | null = 'admin';
vi.mock('@/hooks/useAuth', () => ({
  useAuth: () => ({ role: mockRole }),
}));

function renderBell() {
  return render(
    <MemoryRouter>
      <NotificationBell />
    </MemoryRouter>,
  );
}

const connectionNotification = {
  id: 'conn-1',
  type: 'connection',
  title: "Sharko can't reach your Git connection",
  description: 'The Git connection used for commits and PRs is unreachable.',
  timestamp: new Date().toISOString(),
  read: false,
};

describe('NotificationBell — connection-health alerts', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockRole = 'admin';
    markAllNotificationsRead.mockResolvedValue({});
    markNotificationRead.mockResolvedValue({});
  });

  it('renders a connection-type notification with its icon and title', async () => {
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();

    // Open the dropdown.
    fireEvent.click(screen.getByLabelText('Notifications'));

    await waitFor(() => {
      expect(
        screen.getByText("Sharko can't reach your Git connection"),
      ).toBeInTheDocument();
    });

    // The connection-type icon (🔌) is rendered for the item.
    expect(screen.getByText('🔌')).toBeInTheDocument();
  });

  it('navigates to Settings → Connection when a connection alert is clicked', async () => {
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();

    fireEvent.click(screen.getByLabelText('Notifications'));

    const item = await screen.findByText(
      "Sharko can't reach your Git connection",
    );
    // Click the actionable item (the role=button wrapper).
    fireEvent.click(item);

    expect(mockNavigate).toHaveBeenCalledWith('/settings?section=connections');
  });

  it('does not navigate for non-connection notifications', async () => {
    getNotifications.mockResolvedValue({
      notifications: [
        {
          id: 'up-1',
          type: 'upgrade',
          title: 'New addon version available',
          description: 'argo-cd 2.10.0 is available.',
          timestamp: new Date().toISOString(),
          read: false,
        },
      ],
    });
    renderBell();

    fireEvent.click(screen.getByLabelText('Notifications'));

    const item = await screen.findByText('New addon version available');
    fireEvent.click(item);

    expect(mockNavigate).not.toHaveBeenCalled();
  });
});

// S4: opening the bell with unread notifications marks everything read by
// itself — no per-item or "mark all" button click required.
describe('NotificationBell — opening the bell marks everything read (S4)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockRole = 'admin';
    markAllNotificationsRead.mockResolvedValue({});
    markNotificationRead.mockResolvedValue({});
  });

  it('clears the badge and calls the read-all endpoint exactly once when there is unread', async () => {
    getNotifications.mockResolvedValue({
      notifications: [
        {
          id: 'up-1',
          type: 'upgrade',
          title: 'New addon version available',
          description: 'argo-cd 2.10.0 is available.',
          timestamp: new Date().toISOString(),
          read: false,
        },
        {
          id: 'drift-1',
          type: 'drift',
          title: 'Version drift detected',
          description: 'prometheus differs across clusters.',
          timestamp: new Date().toISOString(),
          read: false,
        },
      ],
    });
    renderBell();

    // Badge shows 2 unread before the bell is opened.
    await waitFor(() => {
      expect(screen.getByText('2')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByLabelText('Notifications'));

    // The badge disappears — the popover header no longer shows a count —
    // and every row loses its unread styling/dot.
    await waitFor(() => {
      expect(screen.getByText('Notifications')).toBeInTheDocument();
      expect(screen.queryByText(/Notifications \(/)).not.toBeInTheDocument();
    });
    expect(screen.queryByText('2')).not.toBeInTheDocument();

    await waitFor(() => {
      expect(markAllNotificationsRead).toHaveBeenCalledTimes(1);
    });
  });

  it('does not call the read-all endpoint when everything is already read', async () => {
    getNotifications.mockResolvedValue({
      notifications: [
        {
          id: 'up-1',
          type: 'upgrade',
          title: 'New addon version available',
          description: 'argo-cd 2.10.0 is available.',
          timestamp: new Date().toISOString(),
          read: true,
        },
      ],
    });
    renderBell();

    await screen.findByLabelText('Notifications');
    fireEvent.click(screen.getByLabelText('Notifications'));

    await screen.findByText('New addon version available');

    expect(markAllNotificationsRead).not.toHaveBeenCalled();
  });

  it('no longer renders a "Mark all as read" button', async () => {
    getNotifications.mockResolvedValue({
      notifications: [
        {
          id: 'up-1',
          type: 'upgrade',
          title: 'New addon version available',
          description: 'argo-cd 2.10.0 is available.',
          timestamp: new Date().toISOString(),
          read: false,
        },
      ],
    });
    renderBell();

    fireEvent.click(screen.getByLabelText('Notifications'));
    await screen.findByText('New addon version available');

    expect(screen.queryByText('Mark all as read')).not.toBeInTheDocument();
  });
});

// V2-cleanup-61.4 (G2): the dropdown used to be a hand-rolled `absolute` div
// with a manual `mousedown` outside-click listener — no Escape handling, no
// focus trap, no ARIA. It's now the shadcn/Radix Popover primitive.
describe('NotificationBell — dropdown keyboard behavior (V2-cleanup-61.4, G2)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    getNotifications.mockResolvedValue({ notifications: [] });
  });

  it('closes on Escape', async () => {
    renderBell();

    fireEvent.click(screen.getByLabelText('Notifications'));
    await waitFor(() => {
      expect(screen.getByText('No notifications')).toBeInTheDocument();
    });

    fireEvent.keyDown(screen.getByText('No notifications'), { key: 'Escape' });

    await waitFor(() => {
      expect(screen.queryByText('No notifications')).not.toBeInTheDocument();
    });
  });

  it('closes on outside click', async () => {
    const user = userEvent.setup();
    renderBell();

    fireEvent.click(screen.getByLabelText('Notifications'));
    await waitFor(() => {
      expect(screen.getByText('No notifications')).toBeInTheDocument();
    });

    // radix-ui 1.6.7 changed dismissable layer behavior to properly handle
    // nested popovers — it now requires the full click event sequence
    // (pointerdown → mousedown → mouseup → click), not just a lone
    // pointerdown. userEvent.click() simulates what a real browser fires.
    await user.click(document.body);

    await waitFor(() => {
      expect(screen.queryByText('No notifications')).not.toBeInTheDocument();
    });
  });
});

const upgradeNotification = {
  id: 'up-1',
  type: 'upgrade',
  title: 'New addon version available',
  description: 'argo-cd 2.10.0 is available.',
  timestamp: new Date().toISOString(),
  read: false,
};

describe('NotificationBell — rows, read marks and viewers (ep3 fix 6)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockRole = 'admin';
    markAllNotificationsRead.mockResolvedValue({});
    markNotificationRead.mockResolvedValue({});
  });

  it('a row that does nothing does not look or act clickable', async () => {
    getNotifications.mockResolvedValue({ notifications: [upgradeNotification] });
    renderBell();
    fireEvent.click(screen.getByLabelText('Notifications'));
    const title = await screen.findByText('New addon version available');
    const row = title.closest('div[class*="border-b"]') as HTMLElement;
    expect(row).not.toHaveAttribute('role');
    expect(row).not.toHaveAttribute('tabindex');
    expect(row.className).not.toContain('cursor-pointer');
    expect(row.className).not.toContain('hover:');
  });

  it('a connection row does look and act clickable', async () => {
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();
    fireEvent.click(screen.getByLabelText('Notifications'));
    const row = await screen.findByRole('button', { name: /reach your Git connection/ });
    expect(row.className).toContain('cursor-pointer');
  });

  it('clicking a connection row that is still unread marks that one row read', async () => {
    markAllNotificationsRead.mockRejectedValue(new Error('nope'));
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();
    await screen.findByText('1');
    fireEvent.click(screen.getByLabelText('Notifications'));
    // The read-all failed, so the row is unread again.
    await waitFor(() => expect(markAllNotificationsRead).toHaveBeenCalled());
    const row = await screen.findByRole('button', { name: /reach your Git connection/ });
    await waitFor(() => expect(screen.getByText('1')).toBeInTheDocument());
    fireEvent.click(row);
    expect(markNotificationRead).toHaveBeenCalledWith('conn-1');
    expect(mockNavigate).toHaveBeenCalledWith('/settings?section=connections');
  });

  it('when the read-all call fails, the unread count comes back', async () => {
    markAllNotificationsRead.mockRejectedValue(new Error('nope'));
    getNotifications.mockResolvedValue({ notifications: [upgradeNotification] });
    renderBell();
    await screen.findByText('1');
    fireEvent.click(screen.getByLabelText('Notifications'));
    await waitFor(() => expect(markAllNotificationsRead).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByText('Notifications (1)')).toBeInTheDocument());
  });

  it('a failed read-all brings back unread marks without wiping newer alerts (ep3 review G5)', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let fail: (e: unknown) => void = () => {};
      markAllNotificationsRead.mockReturnValue(new Promise((_res, rej) => { fail = rej; }));
      const newer = { ...connectionNotification, id: 'newer-1', title: 'A newer alert' };
      getNotifications.mockResolvedValue({ notifications: [upgradeNotification] });
      renderBell();
      await screen.findByText('1');
      fireEvent.click(screen.getByLabelText('Notifications'));
      await waitFor(() => expect(markAllNotificationsRead).toHaveBeenCalled());

      // While the call is still running, the 60 second refresh brings a new alert.
      getNotifications.mockResolvedValue({ notifications: [upgradeNotification, newer] });
      await vi.advanceTimersByTimeAsync(60_100);
      await screen.findByText('A newer alert');

      fail(new Error('nope'));
      // Both are unread again (the old one is put back, the new one never
      // was read), and the newer alert is still in the list.
      await waitFor(() => expect(screen.getByText('Notifications (2)')).toBeInTheDocument());
      expect(screen.getByText('A newer alert')).toBeInTheDocument();
      expect(screen.getByText('New addon version available')).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });

  it('a viewer sees the alerts but nothing tries to clear them', async () => {
    mockRole = 'viewer';
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();
    await screen.findByText('1');
    fireEvent.click(screen.getByLabelText('Notifications'));
    const row = await screen.findByRole('button', { name: /reach your Git connection/ });
    fireEvent.click(row);
    expect(markAllNotificationsRead).not.toHaveBeenCalled();
    expect(markNotificationRead).not.toHaveBeenCalled();
    expect(mockNavigate).toHaveBeenCalledWith('/settings?section=connections');
  });

  it('an operator can clear', async () => {
    mockRole = 'operator';
    getNotifications.mockResolvedValue({ notifications: [upgradeNotification] });
    renderBell();
    await screen.findByText('1');
    fireEvent.click(screen.getByLabelText('Notifications'));
    await waitFor(() => expect(markAllNotificationsRead).toHaveBeenCalledTimes(1));
  });
});

describe('NotificationBell - LO-55 / LO-56 routing and poll rate', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockRole = 'admin';
    markAllNotificationsRead.mockResolvedValue({});
    markNotificationRead.mockResolvedValue({});
  });

  const credNote = {
    id: 'cred-1',
    type: 'connection',
    code: NOTIFICATION_CODES.clusterCredentialCheckFailed,
    title: 'Sharko could not read a cluster login',
    description: 'One cluster login could not be read.',
    timestamp: new Date().toISOString(),
    read: false,
  };

  it('a failed cluster connection note opens the cluster list', async () => {
    getNotifications.mockResolvedValue({
      notifications: [{ ...credNote, id: 'cluster-connection-spoke-2', code: 'cluster_connection_failed', title: 'Connection to spoke-2 failed' }],
    });
    renderBell();
    fireEvent.click(screen.getByLabelText('Notifications'));
    const item = await screen.findByText('Connection to spoke-2 failed');
    expect(CLUSTERS_ACTION_LABEL).toBe('Open Clusters');
    expect(screen.getByText(CLUSTERS_ACTION_LABEL)).toBeInTheDocument();
    fireEvent.click(item);
    expect(mockNavigate).toHaveBeenCalledWith('/clusters');
  });

  it('LO-55: a cluster-login note opens Cluster connections, not Settings', async () => {
    getNotifications.mockResolvedValue({ notifications: [credNote] });
    renderBell();
    fireEvent.click(screen.getByLabelText('Notifications'));
    const item = await screen.findByText('Sharko could not read a cluster login');
    expect(screen.getByText(CLUSTER_CONNECTIONS_ACTION_LABEL)).toBeInTheDocument();
    expect(CLUSTER_CONNECTIONS_ACTION_LABEL).toBe('Open Cluster connections');
    expect(screen.queryByText(/Settings/)).not.toBeInTheDocument();
    fireEvent.click(item);
    expect(mockNavigate).toHaveBeenCalledWith('/secrets/connections');
    expect(mockNavigate).not.toHaveBeenCalledWith('/settings?section=connections');
  });

  it('LO-55: a Git alert still opens Settings, named in the singular', async () => {
    getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
    renderBell();
    fireEvent.click(screen.getByLabelText('Notifications'));
    await screen.findByText("Sharko can't reach your Git connection");
    expect(SETTINGS_CONNECTION_ACTION_LABEL).toBe('Open Settings → Connection');
    expect(screen.getByText('Open Settings → Connection')).toBeInTheDocument();
    expect(screen.queryByText(/Connections/)).not.toBeInTheDocument();
  });

  it('LO-56: polls every 30s normally and every 10s while a connection problem shows', async () => {
    expect(BELL_POLL_MS).toBe(30_000);
    expect(BELL_POLL_PROBLEM_OPEN_MS).toBe(10_000);
    const spy = vi.spyOn(globalThis, 'setInterval');
    try {
      getNotifications.mockResolvedValue({ notifications: [] });
      const quiet = renderBell();
      await waitFor(() => expect(getNotifications).toHaveBeenCalled());
      expect(spy.mock.calls.some((c) => c[1] === BELL_POLL_MS)).toBe(true);
      expect(spy.mock.calls.some((c) => c[1] === BELL_POLL_PROBLEM_OPEN_MS)).toBe(false);
      quiet.unmount();
      spy.mockClear();
      getNotifications.mockResolvedValue({ notifications: [connectionNotification] });
      renderBell();
      await waitFor(() =>
        expect(spy.mock.calls.some((c) => c[1] === BELL_POLL_PROBLEM_OPEN_MS)).toBe(true),
      );
    } finally {
      spy.mockRestore();
    }
  });
});
