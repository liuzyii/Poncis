import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "../lib/api";
import type { Team } from "../lib/types";
import { useWorkspace } from "../lib/store";
import { Button, Dialog, ErrorNotice, Field, useNotice } from "./ui";
import { CharacterInput, CharacterTextarea } from "./character-input";

export function CreateTeamDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [name, setName] = useState(""),
    [description, setDescription] = useState("");
  const client = useQueryClient(),
    notice = useNotice(),
    userId = useWorkspace(state => state.user?.id);
  const create = useMutation({
    mutationFn: (_actorId: string | undefined) =>
      api<Team>("/teams", { method: "POST", body: { name, description } }),
    onSuccess: (team, actorId) => {
      if (useWorkspace.getState().user?.id !== actorId) return;
      useWorkspace.getState().setActiveTeam(team.id);
      void client.invalidateQueries({ queryKey: ["teams"] });
      void client.invalidateQueries({queryKey:["my-team"]});
      onOpenChange(false);
      setName("");
      setDescription("");
      notice("团队已建立，可以开始创建项目了。");
    },
  });
  useEffect(() => {
    setName("");
    setDescription("");
    create.reset();
  }, [userId, create.reset]);
  return (
    <Dialog
      open={open}
      onOpenChange={value=>{if(!create.isPending)onOpenChange(value);}}
      title="新建团队"
      description="创建后，你可以邀请成员、建立项目集。"
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!create.isPending&&name.trim()&&e.currentTarget.reportValidity()) create.mutate(useWorkspace.getState().user?.id);
        }}
      >
        <Field label="团队名称">
          <CharacterInput
            autoFocus
            required
            maxCharacters={200}
            characterLabel="团队名称"
            disabled={create.isPending}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="团队名称"
          />
        </Field>
        <Field label="团队说明（选填）">
          <CharacterTextarea
            rows={3}
            disabled={create.isPending}
            maxCharacters={10000}
            characterLabel="团队说明"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <ErrorNotice error={create.error} />
        <div className="dialog-footer">
          <Button type="button" variant="ghost" disabled={create.isPending} onClick={()=>onOpenChange(false)}>取消</Button>
          <Button busy={create.isPending} type="submit">
            新建团队
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
