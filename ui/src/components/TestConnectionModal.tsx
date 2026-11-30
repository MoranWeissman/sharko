import { useState, useEffect } from 'react';
import { Link } from 'react-router-dom';
import { Loader2, KeyRound } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from '@/components/ui/dialog';
import { testClusterConnection, isTestClusterUnavailable } from '@/services/api';
import { apiFailureSentence } from '@/lib/apiFailure';
import { isCredentialLookupFailure } from '@/lib/verifyStage';
import type { TestClusterUnavailable } from '@/services/api';
import type { VerifyStep } from '@/services/models';
import { TEST_CONNECTION_LABEL, TEST_CONNECTION_HINT, TEST_LOGIN_NOT_READ } from '@/components/ClusterActionHints';
import { SHARKO_CONN_LABEL, SHARKO_CONN_TOOLTIP } from '@/components/WhoseConnectionLabel';

// Per-error-code copy + optional action link for the Test-unavailable
// banner. Production targets are self-hosted K8s + AWS-managed clusters;
// kind/minikube are dev-only and must not anchor production-facing copy.
// The aws-iam-cluster-auth link goes to the published docs page. There is no
// /docs route inside the app, so a path like that would open a blank page.
// (Moved into the modal by V2-cleanup-91.1/F5 — the Test-connection result,
// including this typed guidance, now lives in TestConnectionModal.)
// /en/latest/ is the readthedocs version prefix. Without it the page is a 404.
const AWS_IAM_DOC_URL = 'https://sharko.readthedocs.io/en/latest/operator/aws-iam-cluster-auth/';

function TestUnavailableBanner({ result }: { result: TestClusterUnavailable }) {
  let title: string;
  let body: string;
  let actionTo: string | null = null;
  let actionLabel: string | null = null;

  switch (result.error_code) {
    case 'no_secrets_backend':
      title = 'Cluster test unavailable';
      body = result.error;
      // The secrets backend is chosen under Secrets Provider, not Connection.
      actionTo = '/settings?section=secrets-provider';
      actionLabel = 'Open Settings → Secrets Provider';
      break;
    case 'argocd_provider_iam_required':
      title = 'AWS IAM authentication required';
      body =
        "This cluster uses AWS IAM authentication. Configure AWS credentials for the Sharko pod's role (IRSA, EC2 instance profile, or Pod Identity) to enable Test connection for AWS-managed clusters.";
      actionTo = AWS_IAM_DOC_URL;
      actionLabel = 'Open IAM setup guide';
      break;
    case 'argocd_provider_exec_unsupported':
      title = 'Exec-plugin authentication not supported';
      body =
        'This cluster signs in with a helper program (for example gcloud, azure-cli or aws-iam-authenticator). Sharko cannot run helper programs yet, so it cannot test this cluster. Your other clusters are not affected.';
      // No action link — surface the limitation; there is no in-app fix path.
      break;
    case 'argocd_provider_unsupported_auth':
      title = 'Unrecognized cluster authentication';
      body =
        "Unrecognized authentication shape in this cluster's ArgoCD Secret. Inspect the Secret manually in the argocd namespace (kubectl -n argocd get secret <name> -o yaml).";
      // No action link — manual inspection is the only path.
      break;
  }

  return (
    <div
      role="alert"
      data-testid="test-unavailable-banner"
      data-error-code={result.error_code}
      className="rounded-lg ring-2 ring-amber-300 bg-amber-50 px-3 py-2 dark:ring-amber-700 dark:bg-amber-950/30"
    >
      <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">{title}</p>
      <p className="mt-0.5 text-sm text-amber-700 dark:text-amber-300">{body}</p>
      {actionTo && actionLabel && (
        actionTo.startsWith('http') ? (
          <a
            href={actionTo}
            target="_blank"
            rel="noopener noreferrer"
            className="mt-1 inline-block text-xs font-medium text-amber-800 underline hover:text-amber-900 dark:text-amber-300 dark:hover:text-amber-200"
          >
            {actionLabel}
          </a>
        ) : (
          <Link
            to={actionTo}
            className="mt-1 inline-block text-xs font-medium text-amber-800 underline hover:text-amber-900 dark:text-amber-300 dark:hover:text-amber-200"
          >
            {actionLabel}
          </Link>
        )
      )}
    </div>
  );
}

type TestResult =
  | { reachable?: boolean; success?: boolean; stage?: string; server_version?: string; error?: string; error_message?: string; suggestions?: string[]; steps?: VerifyStep[]; warnings?: string[] }
  | TestClusterUnavailable;

interface TestConnectionModalProps {
  clusterName: string;
  open: boolean;
  onClose: () => void;
  onSuggestionSelect: (suggestion: string) => void;
  // HD1 (V3): the parent (ClusterDetail) persists the last test result in the
  // Diagnostics section, so the modal reports each result back as it lands.
  onResult?: (result: TestResult) => void;
}

export function TestConnectionModal({ clusterName, open, onClose, onSuggestionSelect, onResult }: TestConnectionModalProps) {
  const [result, setResult] = useState<TestResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The test was refused (role) or turned away (request limit): it did not
  // run, so the window says that in plain words and draws no failure.
  const [notRun, setNotRun] = useState<string | null>(null);

  useEffect(() => {
    if (!open) {
      setResult(null);
      setError(null);
      setNotRun(null);
      return;
    }
    setLoading(true);
    setError(null);
    setNotRun(null);
    testClusterConnection(clusterName)
      .then((r) => {
        setResult(r);
        onResult?.(r);
      })
      .catch((e) => {
        const refused = apiFailureSentence(e);
        if (refused) {
          setNotRun(refused);
          return;
        }
        setError(e instanceof Error ? e.message : 'Test failed');
      })
      .finally(() => setLoading(false));
    // onResult is a stable useCallback from the parent; excluded to keep this
    // effect keyed only on open+clusterName (the fetch trigger).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, clusterName]);

  const handleSuggestionClick = (suggestion: string) => {
    onSuggestionSelect(suggestion);
    onClose();
  };

  // The Test endpoint can be "unavailable" for several typed reasons — a
  // missing secrets backend, AWS IAM auth, etc. Those aren't a plain
  // Connected/Unreachable result; they get their own guidance banner with a
  // fix link. isTestClusterUnavailable is the same discriminator the API
  // ships, kept in sync with the contract.
  const unavailable = result !== null && isTestClusterUnavailable(result);
  const testResult = result !== null && !isTestClusterUnavailable(result) ? result : null;
  // Sharko could not read the cluster's login, so it never asked the cluster
  // (ep4 round T). Say that in amber, not a red "failed".
  const loginNotRead = testResult !== null && isCredentialLookupFailure(testResult);

  return (
    <Dialog open={open} onOpenChange={(v) => { if (!v) onClose(); }}>
      <DialogContent className="max-w-2xl max-h-[90%] flex flex-col" data-testid="test-connection-modal">
        <DialogHeader className="shrink-0">
          <DialogTitle>{TEST_CONNECTION_LABEL}: {clusterName}</DialogTitle>
          <DialogDescription>{TEST_CONNECTION_HINT}</DialogDescription>
        </DialogHeader>

        <div className="min-h-0 space-y-4 overflow-y-auto">
        {loading && (
          <div className="flex items-center justify-center py-12">
            <Loader2 className="h-6 w-6 animate-spin text-[#2a5a7a] dark:text-gray-400" />
            <span className="ml-2 text-sm text-[#2a5a7a] dark:text-gray-400">Testing connection...</span>
          </div>
        )}

        {notRun && !loading && (
          <div data-testid="test-not-run" className="rounded-md bg-[#f0f7ff] p-4 text-sm text-[#0a3a5a] ring-1 ring-[#6aade0] dark:bg-gray-800 dark:text-gray-300 dark:ring-gray-700">
            {notRun}
          </div>
        )}

        {error && !loading && (
          <div className="rounded-md bg-red-50 p-4 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-400">
            {error}
          </div>
        )}

        {unavailable && result && !loading && (
          <TestUnavailableBanner result={result as TestClusterUnavailable} />
        )}

        {testResult && !loading && (
          <div className="space-y-4">
            {/* Step-by-step test results */}
            {testResult.steps && testResult.steps.length > 0 && (
              <div className="rounded-lg bg-[#f8fbff] p-3 ring-1 ring-[#d0e4f5] dark:bg-gray-800 dark:ring-gray-700">
                <p className="mb-2 cursor-help text-sm font-semibold text-[#0a2a4a] dark:text-gray-200" title={SHARKO_CONN_TOOLTIP}>
                  Connection test results ({SHARKO_CONN_LABEL}):
                </p>
                <div className="space-y-1">
                  {testResult.steps.map((step, i) => (
                    <div key={i} className="flex items-center gap-2 text-sm">
                      {step.status === 'pass' && (
                        <span className="text-green-600 dark:text-green-400">&#10003;</span>
                      )}
                      {step.status === 'fail' && (
                        <span className="text-red-600 dark:text-red-400">&#10007;</span>
                      )}
                      {step.status === 'skipped' && (
                        <span className="text-[#5a8aaa] dark:text-gray-500">&#9675;</span>
                      )}
                      <span className={
                        step.status === 'pass'
                          ? 'text-[#0a2a4a] dark:text-gray-200'
                          : step.status === 'fail'
                            ? 'text-red-700 dark:text-red-400'
                            : 'text-[#5a8aaa] dark:text-gray-500'
                      }>
                        {step.name}
                        {step.detail && step.status !== 'skipped' && (
                          <span className="ml-1 text-[#3a6a8a] dark:text-gray-400">
                            {step.status === 'fail' ? ` — ${step.detail}` : ` (${step.detail})`}
                          </span>
                        )}
                        {step.status === 'skipped' && (
                          <span className="ml-1 text-[#5a8aaa] dark:text-gray-500">(skipped)</span>
                        )}
                      </span>
                    </div>
                  ))}
                </div>
              </div>
            )}

            {/* Test objects Sharko could not remove. The test still passed. */}
            {testResult.warnings && testResult.warnings.length > 0 && (
              <div className="rounded-lg bg-amber-50 p-3 ring-1 ring-amber-200 dark:bg-amber-900/20 dark:ring-amber-800">
                <ul className="space-y-1 text-sm text-amber-800 dark:text-amber-300">
                  {testResult.warnings.map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              </div>
            )}

            {/* Summary badge — a single text node so the whole
              * "Connected — v1.29.3" line reads as one string. */}
            {loginNotRead && (
              <p data-testid="test-login-not-read" className="text-sm font-medium text-amber-800 dark:text-amber-300">
                {TEST_LOGIN_NOT_READ}
              </p>
            )}
            {/* A pass is a short pill. A failure is a whole sentence (the AWS
              * ones run long), so it is a block that wraps. Inside a round pill
              * the sentence ran over the edge (LO-65). */}
            {(() => {
              const passed = testResult.reachable || testResult.success;
              const tone = passed
                ? 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-400'
                : loginNotRead
                  ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/30 dark:text-amber-300'
                  : 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-400';
              const shape = passed
                ? 'inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-xs font-medium'
                : 'block max-w-full whitespace-normal break-words rounded-lg px-3 py-2 text-sm font-medium';
              return (
                <div title={SHARKO_CONN_TOOLTIP} data-testid="test-result-summary" data-shape={passed ? 'pill' : 'block'} className={`${shape} ${tone}`}>
                  {passed
                    ? `Connected${testResult.server_version ? ` — ${testResult.server_version}` : ''}`
                    : testResult.error || testResult.error_message || 'Unreachable'}
                </div>
              );
            })()}

            {/* Suggestions panel */}
            {!testResult.reachable && !testResult.success && testResult.suggestions && testResult.suggestions.length > 0 && (
              <div className="rounded-lg bg-[#e8f4ff] p-3 ring-2 ring-[#6aade0] dark:bg-gray-800 dark:ring-gray-700">
                <p className="text-sm font-semibold text-[#0a2a4a] dark:text-gray-200">Similar secrets found:</p>
                <div className="mt-1.5 flex flex-wrap gap-1.5">
                  {testResult.suggestions.map((s) => (
                    <button
                      key={s}
                      onClick={() => handleSuggestionClick(s)}
                      className="inline-flex items-center gap-1 rounded-md bg-[#f0f7ff] px-2.5 py-1 text-xs font-medium text-[#0a3a5a] ring-1 ring-[#5a9dd0] hover:bg-[#d6eeff] dark:bg-gray-700 dark:text-gray-200 dark:ring-gray-600 dark:hover:bg-gray-600"
                    >
                      <KeyRound className="h-3 w-3" />
                      {s}
                    </button>
                  ))}
                </div>
              </div>
            )}
            {!testResult.reachable && !testResult.success && !loginNotRead && (!testResult.suggestions || testResult.suggestions.length === 0) && (
              <p className="text-sm text-[#3a6a8a] dark:text-gray-400">
                Set the secret path manually in cluster settings.
              </p>
            )}
          </div>
        )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
