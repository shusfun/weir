// 保护域名清单（GET/PUT /admin/subscriptions/protected-hosts）：管理员维护除中心自身地址外额外需要保护的主机名或 IP。
import { Button, Field, Form, Notice, Textarea } from "@weir/ui";
import { api } from "../api";
import { useFormAction } from "../lib/action";
import { field, useConsoleContext } from "../lib/console-context";
import { useDraft } from "../lib/dirty";
import { useQuery } from "../lib/query";
import { State } from "./feedback";

interface ProtectedHostsDoc {
  hosts: string[];
}

export function parseProtectedHostsText(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

export function ProtectedHostsPanel() {
  const q = useQuery({
    queryKey: ["subscription-protected-hosts"],
    queryFn: () => api("/admin/subscriptions/protected-hosts") as Promise<ProtectedHostsDoc>,
  });
  useConsoleContext({ tab: "保护域名" });
  if (q.isPending || q.error) return <State loading={q.isPending} error={q.error} onRetry={() => q.refetch()} />;
  return (
    <section className="stack">
      <ProtectedHostsForm hosts={q.data.hosts ?? []} saved={() => q.refetch()} />
    </section>
  );
}

function ProtectedHostsForm({ hosts, saved }: { hosts: string[]; saved: () => void }) {
  const draft = useDraft<string>(hosts.join("\n"));
  const save = useFormAction<ProtectedHostsDoc>(
    () => api("/admin/subscriptions/protected-hosts", "PUT", { hosts: parseProtectedHostsText(draft.value) }) as Promise<ProtectedHostsDoc>,
    {
      ok: "已保存保护域名清单",
      fields: { invalid_protected_host: "hosts" },
      onSuccess: (res) => {
        draft.commit((res?.hosts ?? []).join("\n"));
        saved();
      },
    },
  );
  useConsoleContext({
    tab: "保护域名",
    form: [field("hosts", "额外保护的主机", String(parseProtectedHostsText(draft.value).length) + " 项")],
  });
  return (
    <Form busy={save.busy} errors={save.errors} onSubmit={() => void save.submit()}>
      <Notice tone="info">
        中心地址会自动保护，这里填需要额外保护的主机（例如另一个中心域名）。不要填 quick.example.net 这类正常业务域名。
      </Notice>
      <Field
        label="额外保护的主机"
        name="hosts"
        hint="一行一个主机名或 IP；留空表示仅保护中心自身地址。保存时自动去重并忽略空行。"
      >
        <Textarea
          mono
          rows={8}
          value={draft.value}
          onChange={(e) => draft.set(e.target.value)}
          placeholder={"center2.example.com\n203.0.113.10"}
        />
      </Field>
      <div className="actions">
        <Button type="submit" disabled={save.busy} busy={save.busy} busyText="正在保存…">
          保存保护域名
        </Button>
      </div>
      {save.error && <Notice tone="bad">{save.error}</Notice>}
    </Form>
  );
}
