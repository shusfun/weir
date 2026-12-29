import { useEffect, useState } from "react";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  Field,
  Form,
  Input,
} from "@weir/ui";
import { useConsoleContext } from "../../lib/console-context";
import type { ClientDeviceView } from "./types";

export function SpeedtestDialog({
  device,
  lines,
  busy,
  onClose,
  onSubmit,
}: {
  device: ClientDeviceView | null;
  lines: string[];
  busy: boolean;
  onClose: () => void;
  onSubmit: (line: string) => Promise<void> | void;
}) {
  const open = device !== null;
  const [line, setLine] = useState("");
  const [error, setError] = useState<string | null>(null);

  useConsoleContext(open ? { dialog: { title: "线路测速" } } : null);

  useEffect(() => {
    if (!open) {
      setLine("");
      setError(null);
    }
  }, [open]);

  const handleSubmit = async () => {
    const trimmed = line.trim();
    if (!trimmed) {
      setError("请选择或输入要测速的线路名称。");
      return;
    }
    if (trimmed.length > 64) {
      setError("线路名称最多 64 个字符。");
      return;
    }
    setError(null);
    await onSubmit(trimmed);
  };

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent size="sm">
        <DialogTitle>线路测速</DialogTitle>
        <DialogDescription>
          {device ? `向「${device.name}」下发单条线路测速诊断。` : "向设备下发单条线路测速诊断。"}
        </DialogDescription>
        <Form busy={busy} onSubmit={() => void handleSubmit()}>
          <Field label="线路名称" required hint="须与设备订阅配置中的代理名称一致。">
            <Input
              autoFocus
              value={line}
              maxLength={64}
              placeholder={lines.length > 0 ? `例如：${lines[0]}` : "输入代理线路名称"}
              onChange={(e) => {
                setLine(e.target.value);
                if (error) setError(null);
              }}
            />
          </Field>
          {lines.length > 0 && (
            <div className="flex flex-wrap gap-1.5">
              {lines.slice(0, 12).map((name) => (
                <Button
                  key={name}
                  type="button"
                  size="xs"
                  variant={line.trim() === name ? "default" : "outline"}
                  className="whitespace-nowrap"
                  onClick={() => {
                    setLine(name);
                    if (error) setError(null);
                  }}
                >
                  {name}
                </Button>
              ))}
            </div>
          )}
          <DialogFooter error={error}>
            <Button type="button" variant="ghost" className="whitespace-nowrap" onClick={onClose}>
              取消
            </Button>
            <Button type="submit" className="whitespace-nowrap" busy={busy} busyText="下发中…">
              发起测速
            </Button>
          </DialogFooter>
        </Form>
      </DialogContent>
    </Dialog>
  );
}
