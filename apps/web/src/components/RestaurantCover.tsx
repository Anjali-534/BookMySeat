import { posterColors } from "@bookmyseat/types";

type Props = { slug: string; name: string; photo?: string | null; className?: string };

/**
 * Restaurant cover photo (landscape). Without a photo (all demo restaurants) it draws a
 * placeholder gradient derived from the slug plus the name. No real artwork is used.
 */
export function RestaurantCover({ slug, name, photo, className = "" }: Props) {
  if (photo) {
    // eslint-disable-next-line @next/next/no-img-element
    return <img src={photo} alt={`${name}`} className={`aspect-[16/10] w-full rounded-card object-cover ${className}`} />;
  }
  const [a, b] = posterColors(slug);
  return (
    <div
      role="img"
      aria-label={`${name} (placeholder photo)`}
      className={`flex aspect-[16/10] w-full flex-col justify-end overflow-hidden rounded-card p-4 text-white ${className}`}
      style={{ backgroundImage: `linear-gradient(135deg, ${a}, ${b})` }}
    >
      <span className="text-[10px] font-medium uppercase tracking-widest text-white/60">Placeholder</span>
      <span className="mt-1 text-lg font-bold leading-tight">{name}</span>
    </div>
  );
}
