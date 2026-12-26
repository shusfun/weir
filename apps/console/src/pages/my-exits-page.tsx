import { Link } from "react-router-dom";
import { Button, PageHeader, SkeletonCards } from "@weir/ui";
import { api } from "../api";
import { useQuery } from "../lib/query";
import { useConsoleContext } from "../lib/console-context";
import { State } from "../components/feedback";
import { MyExits } from "../components/my-exits";
import { ChainPanel } from "../components/link-panel";

type SelfAccount = {
  allow_chain?: boolean;
};

export function MyExitsPage() {
  const account = useQuery({
    queryKey: ["self-account"],
    queryFn: () => api("/me") as Promise<SelfAccount>,
  });
  useConsoleContext({ page: "我的落地代理" });
  const canSave = Boolean(account.data?.allow_chain);
  return (
    <div className="stack">
      <PageHeader
        size="data"
        title="我的落地代理"
        description="管理自建落地代理与链式线路；流量只在入口节点计量一次。"
        actions={
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" render={<Link to="/my/nodes" />}>我的节点</Button>
            <Button variant="outline" render={<Link to="/proxy" />}>分组与分流</Button>
          </div>
        }
      />
      {account.isPending || account.error ? (
        <State loading={account.isPending} error={account.error} onRetry={() => void account.refetch()} skeleton={<SkeletonCards count={2} lines={2} />} />
      ) : (
        <>
          <MyExits canSave={canSave} />
          <ChainPanel base="/me" admin={false} />
        </>
      )}
    </div>
  );
}
