// What GitHub's alerts look like: a quote that starts with its kind.

import { t } from "../lib/i18n.ts";
import type { IconName } from "./iconPaths.ts";

export const ALERTS: Record<string, { icon: IconName; color: string; label: () => string }> = {
  NOTE: { icon: "info", color: "sky", label: () => t("Note", "참고") },
  TIP: { icon: "circle-check", color: "mint", label: () => t("Tip", "도움말") },
  IMPORTANT: { icon: "info", color: "lilac", label: () => t("Important", "중요") },
  WARNING: { icon: "triangle-alert", color: "apricot", label: () => t("Warning", "주의") },
  CAUTION: { icon: "triangle-alert", color: "del", label: () => t("Caution", "경고") },
};
