import { SubscriptionGuide } from "./subscription-guide";
import { toGuideSubscriptions, type PublicSubscriptionCard } from "../lib/public-pages";

export type { PublicSubscriptionCard };

export function PublicSubscriptions({ items }: { items: PublicSubscriptionCard[] }) {
  return <SubscriptionGuide items={toGuideSubscriptions(items)} />;
}
