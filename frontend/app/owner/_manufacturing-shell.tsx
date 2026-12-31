import { redirect } from "next/navigation";
import { auth } from "@/lib/auth";
import { getOutletContext } from "@/lib/outlet-context";
import { outletLogoUrl } from "@/lib/outlet-branding";
import { userMenuUser } from "@/lib/session-user";
import { AppShell } from "@/components/shell/app-shell";

export async function OwnerManufacturingShell({ title, children }: {
  title: string; children: React.ReactNode;
}) {
  const session = await auth();
  if (!session?.user) redirect("/login");
  if (session.user.role !== "OWNER" && session.user.role !== "DEVELOPER") redirect("/cashier");
  if (!session.user.goToken) redirect("/login");
  const outlet = await getOutletContext();
  return (
    <AppShell
      role={session.user.role === "DEVELOPER" ? "DEVELOPER" : "OWNER"}
      user={userMenuUser(session)}
      outlet={{ name: outlet?.name ?? "Outlet", logoUrl: outlet ? outletLogoUrl(outlet) : null, address: outlet?.address ?? null }}
      crumb="Manufaktur"
      title={title}
      subtitle={outlet?.name ?? "Kelola proses produksi"}
    >
      {children}
    </AppShell>
  );
}
