import { useEffect, useState } from "react";
import { Route, Routes } from "react-router-dom";

interface HealthPayload {
  status: string;
  db: string;
  poolCounts?: Record<string, number>;
}

type HealthState =
  | { kind: "loading" }
  | { kind: "online"; payload: HealthPayload }
  | { kind: "offline"; message: string };

const API_URL = import.meta.env.VITE_API_URL ?? "http://localhost:8080";
const WS_URL = import.meta.env.VITE_WS_URL ?? "ws://localhost:8080/ws";

/**
 * HealthPlaceholder renders the temporary M0 shell showing API health status
 * and verifying environment wiring before gameplay routes land in M5.
 */
function HealthPlaceholder() {
  const [health, setHealth] = useState<HealthState>({ kind: "loading" });

  useEffect(() => {
    const controller = new AbortController();

    async function checkHealth() {
      try {
        const res = await fetch(`${API_URL}/api/health`, {
          signal: controller.signal,
        });
        if (!res.ok) {
          setHealth({
            kind: "offline",
            message: `Health endpoint returned HTTP ${res.status}`,
          });
          return;
        }
        const payload = (await res.json()) as HealthPayload;
        setHealth({ kind: "online", payload });
      } catch (err) {
        if (controller.signal.aborted) {
          return;
        }
        const message =
          err instanceof Error ? err.message : "Backend not reachable";
        setHealth({ kind: "offline", message });
      }
    }

    void checkHealth();
    return () => controller.abort();
  }, []);

  return (
    <main className="min-h-screen flex items-center justify-center p-6">
      <section className="w-full max-w-lg rounded-2xl border border-slate-800 bg-slate-900/80 p-8 shadow-xl">
        <p className="text-xs font-semibold uppercase tracking-widest text-emerald-400">
          GuessTheElo · M0 Scaffold
        </p>
        <h1 className="mt-2 text-3xl font-bold tracking-tight text-slate-50">
          System Health
        </h1>
        <p className="mt-2 text-sm text-slate-400">
          Frontend SPA is running. API and WebSocket endpoints are configured
          via environment variables.
        </p>

        <dl className="mt-6 space-y-3 rounded-xl border border-slate-800 bg-slate-950/60 p-4 text-sm">
          <div className="flex items-center justify-between gap-4">
            <dt className="text-slate-400">API URL</dt>
            <dd className="font-mono text-slate-200">{API_URL}</dd>
          </div>
          <div className="flex items-center justify-between gap-4">
            <dt className="text-slate-400">WebSocket URL</dt>
            <dd className="font-mono text-slate-200">{WS_URL}</dd>
          </div>
          <div className="flex items-center justify-between gap-4">
            <dt className="text-slate-400">Backend Status</dt>
            <dd className="font-medium">
              {health.kind === "loading" && (
                <span className="text-slate-400">Checking...</span>
              )}
              {health.kind === "online" && (
                <span className="text-emerald-400">
                  {health.payload.status} (db: {health.payload.db})
                </span>
              )}
              {health.kind === "offline" && (
                <span className="text-amber-400">
                  Offline ({health.message})
                </span>
              )}
            </dd>
          </div>
        </dl>

        {health.kind === "online" && health.payload.poolCounts && (
          <div className="mt-4">
            <h2 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
              Game Pool Counts
            </h2>
            <div className="mt-2 grid grid-cols-5 gap-2 text-center text-xs">
              {Object.entries(health.payload.poolCounts).map(
                ([bucket, count]) => (
                  <div
                    key={bucket}
                    className="rounded-lg border border-slate-800 bg-slate-950/60 p-2"
                  >
                    <div className="font-mono text-slate-400">{bucket}</div>
                    <div className="mt-1 font-semibold text-slate-100">
                      {count}
                    </div>
                  </div>
                ),
              )}
            </div>
          </div>
        )}
      </section>
    </main>
  );
}

/**
 * App mounts the top-level React Router routes for GuessTheElo.
 */
export default function App() {
  return (
    <Routes>
      <Route path="*" element={<HealthPlaceholder />} />
    </Routes>
  );
}
