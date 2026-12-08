import "./globals.css";
import "./live-events/live-events.css";
import "./apgic-theme.css";
import PersonalNavLink from "../src/personal-nav-link";

export const metadata = {
  title: "APGIC — подобрать специалиста под ваш запрос",
  description: "Опишите ситуацию своими словами, подтвердите запрос и выберите подходящего специалиста и время.",
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="ru">
      <body><PersonalNavLink />{children}</body>
    </html>
  );
}
