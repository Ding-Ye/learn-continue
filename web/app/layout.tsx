import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "learn-continue",
  description:
    "Learn how Continue's core engine really works by re-implementing it in Go, chapter by chapter, each paired with the upstream TypeScript source.",
};

export default function RootLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  return (
    <html lang="zh">
      <body>{children}</body>
    </html>
  );
}
