export type ProductionYieldEstimate = {
  basis_quantity_grams: string;
  estimated_output_grams: string;
  expected_cooked_soybean_min_grams: string | null;
  expected_cooked_soybean_max_grams: string | null;
  estimated_pre_fermentation_mix_min_grams: string | null;
  estimated_pre_fermentation_mix_max_grams: string | null;
};

export type ProductionYieldSummary = {
  drySoybeanGrams: number;
  cookedDrainedSoybeanGrams: number;
  preFermentationMixGrams: number;
};

/**
 * Scale the recipe's intermediate-stage values to the operator's entered
 * saleable bulk output. All input and result quantities use grams.
 */
export function deriveProductionYieldSummary(
  goodBulkOutputGrams: string | number,
  estimate: ProductionYieldEstimate | null | undefined,
): ProductionYieldSummary | null {
  if (!estimate) return null;

  const output = Number(goodBulkOutputGrams);
  const basis = Number(estimate.basis_quantity_grams);
  const estimatedOutput = Number(estimate.estimated_output_grams);
  const cookedMin = Number(estimate.expected_cooked_soybean_min_grams);
  const cookedMax = Number(estimate.expected_cooked_soybean_max_grams);
  const mixMin = Number(estimate.estimated_pre_fermentation_mix_min_grams);
  const mixMax = Number(estimate.estimated_pre_fermentation_mix_max_grams);

  const values = [output, basis, estimatedOutput, cookedMin, cookedMax, mixMin, mixMax];
  if (
    values.some((value) => !Number.isFinite(value) || value <= 0) ||
    cookedMax < cookedMin ||
    mixMax < mixMin
  ) {
    return null;
  }

  const scale = output / estimatedOutput;
  const summary = {
    drySoybeanGrams: basis * scale,
    cookedDrainedSoybeanGrams: ((cookedMin + cookedMax) / 2) * scale,
    preFermentationMixGrams: ((mixMin + mixMax) / 2) * scale,
  };

  if (Object.values(summary).some((value) => !Number.isFinite(value) || value <= 0)) {
    return null;
  }

  return summary;
}
