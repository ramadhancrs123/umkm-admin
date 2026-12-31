import { OwnerManufacturingShell } from "../_manufacturing-shell";
import { RecipesClient } from "./recipes-client";

export default async function OwnerRecipesPage() {
  return <OwnerManufacturingShell title="BOM & Resep"><RecipesClient /></OwnerManufacturingShell>;
}
