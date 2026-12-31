import type { NextConfig } from "next";

// Daftar hostname perangkat di LAN yang boleh memuat aset/HMR Next.js
// saat development. Isi DEV_ALLOWED_ORIGINS dengan hostname/IP saja,
// pisahkan koma, tanpa skema maupun port.
const devAllowedOrigins = (process.env.DEV_ALLOWED_ORIGINS ?? "")
  .split(",")
  .map((origin) => origin.trim())
  .filter(Boolean);

const nextConfig: NextConfig = {
  ...(process.env.NODE_ENV === "development" && devAllowedOrigins.length > 0
    ? { allowedDevOrigins: devAllowedOrigins }
    : {}),
  cacheComponents: true,
  partialPrefetching: true,
  // Standalone output is used only by the Docker image. Vercel builds
  // Next.js through its native platform adapter and should own the output.
  ...(process.env.VERCEL ? {} : { output: "standalone" }),
  turbopack: {
    rules: {
      "*.css": {
        loaders: ["@tailwindcss/turbopack"],
        as: "*.css",
      },
    },
  },
};

export default nextConfig;
