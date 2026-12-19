export function Landscape() {
  return (
    <svg className="scene" viewBox="0 0 790 130" preserveAspectRatio="xMaxYMid slice" aria-hidden="true">
      <defs>
        <linearGradient id="sky" x2="0" y2="1">
          <stop stopColor="var(--scene-sky-top)" />
          <stop offset="1" stopColor="var(--scene-sky-end)" />
        </linearGradient>
        <linearGradient id="fade">
          <stop stopColor="white" stopOpacity="0" />
          <stop offset=".43" stopColor="white" />
        </linearGradient>
        <mask id="mist">
          <rect width="790" height="130" fill="url(#fade)" />
        </mask>
        <path id="pine" d="M0 0 -7 18 -4 17 -11 31 -6 30 -14 45 14 45 6 30 11 31 4 17 7 18Z M-1 44h3v7h-3z" />
      </defs>
      <g mask="url(#mist)">
        <rect width="790" height="130" fill="url(#sky)" />
        <g className="stars" fill="#e1fff6">
          {Array.from({ length: 65 }, (_, n) => (
            <circle
              key={n}
              cx={(n * 353) % 790}
              cy={(n * n * 31) % 82}
              r={n % 5 ? 0.6 : 1.2}
              opacity={0.35 + (n % 4) * 0.18}
            />
          ))}
        </g>
        <circle cx="552" cy="39" r="37" fill="#ffe993" opacity=".06" />
        <circle cx="552" cy="39" r="26" fill="#fff3ac" opacity=".1" />
        <circle cx="552" cy="39" r="18" fill="#fff1bb" />
        <path
          fill="var(--scene-ridge)"
          d="M0 110 110 55 252 92 390 29 427 48 446 39 532 78 617 30 655 46 718 15 790 60V130H0"
        />
        <path
          fill="#d2eddf"
          opacity=".47"
          d="m348 48 42-19 37 19-33-10-10 6-5-4zM592 44l25-14 38 16-34-9-5 4-6-2z"
        />
        <path fill="var(--scene-hill)" d="M0 81 265 105 376 64 401 73 465 50 560 78 735 30 790 47V130H0" />
        <path fill="var(--scene-wood)" d="M40 104Q240 48 440 92T790 58V130H40" />
        <path fill="var(--scene-water)" d="M270 91H600L424 130H200" />
        <path stroke="#e1f4bd" opacity=".65" d="M458 95h51m-71 6h33m-69 7h65m-112 6h24" />
        {Array.from({ length: 42 }, (_, n) => (
          <use
            key={n}
            href="#pine"
            fill="var(--scene-wood)"
            transform={`translate(${226 + n * 13} ${70 + Math.sin(n * 0.27) * 6 - Math.cos(n * 4) * 6}) scale(.38)`}
          />
        ))}
        <path fill="var(--scene-bank)" d="M385 130Q567 68 790 91V130" />
        <path fill="#dbba7a" d="M599 100Q540 111 593 118T571 130H546Q620 122 571 118T599 100" />
        <g transform="translate(572 49) scale(.77)">
          <path fill="#3c3540" d="M74 2h10v33H74z" />
          <path fill="#eab774" d="M4 35 36 4 69 35V70H4z" />
          <path fill="#985844" d="M69 34h54v36H69z" />
          <path fill="#a24d35" d="M34 0h62l38 39H68z" />
          <path fill="none" stroke="#142b30" strokeWidth="6" d="M-4 39 35 1l36 38h62" />
          <path fill="#14383b" d="M29 46h14v24H29z" />
          <path
            fill="#ffef9d"
            stroke="#824f2e"
            strokeWidth="2"
            d="M14 44h9v12h-9zm35 0h9v12h-9zM30 23h10v11H30zm52 23h13v13H82zm21 0h13v13h-13z"
          />
        </g>
        {[
          [310, 62, 1],
          [359, 77, 0.9],
          [515, 58, 1],
          [536, 45, 1.3],
          [555, 68, 0.8],
          [687, 42, 1.5],
          [714, 24, 2],
          [735, 51, 1.3],
          [770, 5, 2.7],
          [398, 94, 0.8],
          [256, 48, 1.6],
        ].map(([x, y, s]) => (
          <use key={x} href="#pine" fill="var(--scene-near)" transform={`translate(${x} ${y}) scale(${s})`} />
        ))}
        <path fill="var(--scene-near)" d="M0 96Q320 81 478 130H0M604 130Q696 98 790 88V130" />
      </g>
    </svg>
  );
}
