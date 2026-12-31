import type { Metadata, Viewport } from "next";
import type { ReactNode } from "react";
import "./globals.css";
import { Shell } from "./shell";

const title = "Worlo: what can’t be undone takes two signatures", description = "People and AI agents ask before they delete, grant or switch off something important. Others approve the exact operation, and it runs once.";
export const metadata: Metadata = { title: "Worlo", description, metadataBase: new URL(process.env.SITE_ORIGIN ?? "http://localhost:8080"),
  openGraph: { title, description, siteName: "Worlo", type: "website", images: [{ url: "/og.png", width: 1200, height: 630, alt: "Worlo. What can’t be undone takes two signatures." }] }, twitter: { card: "summary_large_image" } };
export const viewport: Viewport = { themeColor: "#ffe14f" };
export default function Layout({ children }: { children: ReactNode }) {
  return <html lang="en"><body><Shell>{children}</Shell></body></html>;
}
