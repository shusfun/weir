// 站点品牌与图标设置：自定义站点名称、支持地址，以及登录页与控制台图标的上传/移除。
import { useState } from "react";
import { Button, Field, FilePicker, Form, FormGrid, Input, Notice, useConfirm } from "@weir/ui";
import { Trash2 } from "lucide-react";
import { api } from "../api";
import { useFormAction, useRowAction } from "../lib/action";
import { isHttpUrl, useBrandQuery } from "../lib/brand";
import { useDraft } from "../lib/dirty";
import { useLogo } from "./brand-mark";
import { State } from "./feedback";
import { Section } from "./system-settings";

export function LogoSettings() {
  const brand = useBrandQuery();
  const logo = useLogo();
  const confirm = useConfirm();
  const [logoError, setLogoError] = useState("");
  const remoteBrand = brand.data ?? { name: "Weir", support_url: "", has_logo: false, logo_version: "0" };
  const draft = useDraft({ name: remoteBrand.name, support_url: remoteBrand.support_url });
  const f = draft.value;
  const dirty = draft.changed;
  const nameError = f.name.trim().length === 0 ? "站点名称不能为空" : f.name.trim().length > 60 ? "站点名称最多 60 个字符" : "";
  const supportError = f.support_url.trim() && !isHttpUrl(f.support_url) ? "支持地址须以 http:// 或 https:// 开头" : "";
  const saveBrand = useFormAction(
    () => api("/admin/settings/brand", "PUT", { name: f.name.trim(), support_url: f.support_url.trim() }),
    {
      ok: "站点品牌已保存",
      invalidate: [["brand"], ["logo"]],
      fields: { invalid_brand_settings: "name" },
      onSuccess: () => {
        draft.commit({ name: f.name.trim(), support_url: f.support_url.trim() });
      },
    },
  );
  const { run, isBusy } = useRowAction({ invalidate: [["logo"], ["brand"]] });

  async function upload(file: File) {
    setLogoError("");
    try {
      const data = await new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(String(reader.result));
        reader.onerror = () => reject(new Error("图片读取失败"));
        reader.readAsDataURL(file);
      });
      await run("upload", () => api("/admin/settings/logo", "PUT", { data }), "图标已保存");
    } catch (e) {
      setLogoError(e instanceof Error ? e.message : "图片读取失败");
    }
  }

  return (
    <Section title="站点品牌与图标" description="配置站点名称、支持地址，以及登录页、订阅页和控制台使用的图标。">
      <div className="stack">
        {brand.isPending ? (
          <State loading />
        ) : brand.error ? (
          <State error={brand.error} onRetry={() => void brand.refetch()} />
        ) : (
          <Form
            busy={saveBrand.busy}
            errors={saveBrand.errors}
            onSubmit={() => {
              if (nameError || supportError) return;
              void saveBrand.submit();
            }}
          >
            <FormGrid>
              <Field label="站点名称" name="name" required customError={nameError} hint="显示在左上角品牌位、浏览器标签页、登录页与订阅导入名中。">
                <Input required maxLength={60} value={f.name} onChange={(e) => draft.set({ ...f, name: e.target.value })} placeholder="Weir" />
              </Field>
              <Field label="支持地址（可选）" name="support_url" customError={supportError} hint="填写帮助中心或客服网页链接，展示在登录页和订阅导入引导中。">
                <Input type="url" value={f.support_url} onChange={(e) => draft.set({ ...f, support_url: e.target.value })} placeholder="https://example.com/help" />
              </Field>
            </FormGrid>
            <div className="actions">
              <Button type="submit" disabled={saveBrand.busy || !dirty || Boolean(nameError || supportError)} busy={saveBrand.busy} busyText="正在保存…">
                保存品牌设置
              </Button>
              {dirty && (
                <Button type="button" variant="ghost" disabled={saveBrand.busy} onClick={draft.reset}>
                  放弃修改
                </Button>
              )}
            </div>
            {saveBrand.error && <Notice tone="bad">{saveBrand.error}</Notice>}
          </Form>
        )}

        {logo.isPending || logo.error || !logo.data ? (
          <State loading={logo.isPending} error={logo.error} onRetry={() => void logo.refetch()} />
        ) : (
          <div className="stack border-t border-[var(--weir-line-soft)] pt-[var(--weir-space-4)]">
            {logo.data.configured ? (
              <img src={logo.data.src} alt="当前站点图标" width={64} height={64} className="object-contain" />
            ) : (
              <State empty="尚未上传自定义图标（使用品牌首字母默认图标）" />
            )}
            <Field label="上传站点图标" error={logoError} hint="PNG、JPEG 或 GIF，最大 512 KiB，边长不超过 1024 像素。">
              <FilePicker
                accept="image/png,image/jpeg,image/gif"
                maxBytes={512 * 1024}
                disabled={isBusy()}
                onError={setLogoError}
                onFile={(file) => void upload(file)}
              >
                选择图片，或拖到这里
              </FilePicker>
            </Field>
            {logo.data.configured && (
              <div>
                <Button
                  variant="outline"
                  disabled={isBusy()}
                  busy={isBusy("remove")}
                  busyText="正在移除…"
                  onClick={async () => {
                    if (await confirm({ title: "移除站点图标？", confirmText: "移除", tone: "danger" })) {
                      await run("remove", () => api("/admin/settings/logo", "DELETE"), "图标已移除");
                    }
                  }}
                >
                  <Trash2 />
                  移除图标
                </Button>
              </div>
            )}
          </div>
        )}
      </div>
    </Section>
  );
}
