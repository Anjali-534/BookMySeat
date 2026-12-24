import { formatDateOnly } from "@bookmyseat/types";
import { serverApi } from "@bookmyseat/web-core/server";
import { MovieForm, MovieStatusToggle } from "@/components/AdminForms";
import { authConfig } from "@/lib/auth-config";

export const metadata = { title: "Movies" };

export default async function MoviesPage() {
  const api = await serverApi(authConfig);
  const { data } = await api.GET("/api/v1/admin/movies");
  const movies = data?.movies ?? [];
  return (
    <div className="grid gap-6 lg:grid-cols-[1fr_360px]">
      <section className="rounded-card border border-line bg-surface shadow-card">
        <h1 className="border-b border-line px-5 py-3 font-medium">Movies ({movies.length})</h1>
        <ul className="divide-y divide-line">
          {movies.map((m) => (
            <li key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-5 py-3 text-sm">
              <span>
                <span className={`font-medium ${m.status === "archived" ? "text-muted line-through" : ""}`}>{m.title}</span>
                <span className="block text-xs text-muted">
                  {m.certificate} · {m.duration_min} min · {m.languages.join(", ")} · releases {formatDateOnly(m.release_date)}
                  {m.poster_url ? "" : " · placeholder poster"}
                </span>
              </span>
              <MovieStatusToggle id={m.id} status={m.status ?? "active"} />
            </li>
          ))}
        </ul>
      </section>
      <aside>
        <MovieForm />
      </aside>
    </div>
  );
}
