import { posterColors } from "@bookmyseat/types";

type Props = { slug: string; title: string; posterUrl?: string | null; className?: string };

/**
 * Movie poster. Without a poster_url (all demo movies) it draws a placeholder:
 * a gradient derived from the slug plus the title. No real artwork is used.
 */
export function Poster({ slug, title, posterUrl, className = "" }: Props) {
  if (posterUrl) {
    // eslint-disable-next-line @next/next/no-img-element
    return <img src={posterUrl} alt={`${title} poster`} className={`aspect-[2/3] w-full rounded-card object-cover ${className}`} />;
  }
  const [a, b] = posterColors(slug);
  return (
    <div
      role="img"
      aria-label={`${title} (placeholder poster)`}
      className={`flex aspect-[2/3] w-full flex-col justify-end overflow-hidden rounded-card p-4 text-white ${className}`}
      style={{ backgroundImage: `linear-gradient(160deg, ${a}, ${b})` }}
    >
      <span className="text-[10px] font-medium uppercase tracking-widest text-white/60">Placeholder</span>
      <span className="mt-1 text-lg font-bold leading-tight">{title}</span>
    </div>
  );
}
