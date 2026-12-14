export function HalftoneLogo({ size = 20 }: { size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 20 20"
      fill="none"
      aria-hidden="true"
      className="shrink-0"
    >
      <rect x="0.5" y="0.5" width="19" height="19" rx="2" fill="#0F0F12" stroke="#2D2D36" />
      {/* Column 1: full density */}
      <rect x="3" y="3" width="3" height="3" fill="#F2F2F2" />
      <rect x="3" y="6.8" width="3" height="3" fill="#F2F2F2" />
      <rect x="3" y="10.6" width="3" height="3" fill="#F2F2F2" />
      <rect x="3" y="14.4" width="3" height="2.6" fill="#F2F2F2" />
      {/* Column 2: medium-high density */}
      <rect x="7" y="3" width="2.6" height="2.6" fill="#D4D4D8" />
      <rect x="7" y="7" width="2.6" height="2.6" fill="#D4D4D8" />
      <rect x="7" y="11" width="2.6" height="2.6" fill="#D4D4D8" />
      <rect x="7" y="14.8" width="2.6" height="2.2" fill="#A1A1AA" />
      {/* Column 3: medium-low density */}
      <rect x="11" y="4" width="2" height="2" fill="#8A8A93" />
      <rect x="11" y="8.2" width="2" height="2" fill="#8A8A93" />
      <rect x="11" y="12.4" width="2" height="2" fill="#8A8A93" />
      {/* Column 4: sparse */}
      <rect x="14.8" y="6" width="1.6" height="1.6" fill="#55555E" />
      <rect x="14.8" y="10.5" width="1.6" height="1.6" fill="#55555E" />
      <rect x="14.8" y="14.5" width="1.6" height="1.6" fill="#55555E" />
    </svg>
  );
}
