/** Line icons drawn on a 20 by 20 grid. They sit beside words and never replace them. */
const paths = {
  overview: "M3.5 10.5h5v6h-5zM3.5 3.5h5v4h-5zM11.5 3.5h5v6h-5zM11.5 12.5h5v4h-5z",
  requests: "M4 5h12M4 10h12M4 15h7",
  connect: "M7.5 12.5l5-5M8.5 5.8l1.8-1.8a4 4 0 015.7 5.7l-1.8 1.8M11.5 14.2L9.700 16a4 4 0 01-5.700-5.700l1.800-1.800",
  operations: "M3.500 4.500h13v11h-13zM6.500 8l2 2-2 2M10.500 12h3",
  phone: "M6 2.500h8v15H6zM9 15h2",
  people: "M7.500 9.500a3 3 0 100-6 3 3 0 000 6zM2.500 16.500c0-3 2.200-4.500 5-4.500s5 1.500 5 4.500M13 9.300a2.700 2.700 0 000-5.300M14.500 12.300c1.900.500 3 1.900 3 4.200",
  policy: "M10 2.500l6 2.200v4.800c0 3.800-2.500 6.500-6 8-3.500-1.500-6-4.200-6-8V4.700zM7.500 10l1.800 1.800 3.400-3.600",
  evidence: "M5 2.500h7l3.500 3.500v11.500H5zM12 2.500V6h3.500M7.500 10h5M7.500 13h5",
  devices: "M2.500 4h10.500v8H2.500zM5.500 15h4.500M14.500 8h3v8h-3z",
  search: "M9 14.500a5.500 5.500 0 100-11 5.500 5.500 0 000 11zM13 13l4 4",
  menu: "M3.500 5.500h13M3.500 10h13M3.500 14.500h13",
  close: "M5 5l10 10M15 5L5 15",
  done: "M4.500 10.500l3.500 3.500 7.500-8",
  stop: "M10 17a7 7 0 100-14 7 7 0 000 14zM5.200 5.200l9.600 9.600",
  wait: "M10 17a7 7 0 100-14 7 7 0 000 14zM10 6v4.300l2.700 1.700",
  warn: "M10 3.500l7 12.500H3zM10 8.500v3.500M10 14v.2",
  bell: "M5 14V9a5 5 0 0110 0v5l1.500 1.500h-13zM8.500 17.500h3",
  incident: "M10 3.500l7 12.500H3zM10 8.500v3.500M10 14v.2",
  settings: "M3.500 6h8M15 6h1.500M3.500 14H5M8.500 14h8M13.200 7.800a1.800 1.800 0 100-3.600 1.800 1.800 0 000 3.600zM6.800 15.800a1.800 1.800 0 100-3.600 1.800 1.800 0 000 3.600z",
  rules: "M4 5.500l1.300 1.300L7.500 4.500M10.500 5.500H16M4 13.500l1.300 1.300 2.200-2.300M10.500 13.500H16",
  calendar: "M3.500 4.500h13v12h-13zM3.500 8.500h13M7 2.500v4M13 2.500v4",
  key: "M6.500 13.500a3.500 3.500 0 100-7 3.500 3.500 0 000 7zM10 10h7.500v3M14.500 10v2.200",
  computer: "M4 4.500h12v8.500H4zM2 16.500h16",
  arrow: "M4 10h12M11.500 5.500L16 10l-4.500 4.500",
  practice: "M7.500 2.500h5M8.500 2.500v5L4 15.500a1.300 1.300 0 001.200 2h9.600a1.300 1.300 0 001.200-2l-4.500-8v-5M6.500 12.500h7",
};
export type IconName = keyof typeof paths;
export const Icon = ({ name, size = 18 }: { name: IconName; size?: number }) =>
  <svg className="icon" width={size} height={size} viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name]} /></svg>;
