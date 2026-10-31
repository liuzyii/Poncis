import { Check, ChevronRight, Users } from "lucide-react";
import { useEffect, useState } from "react";
import type { Team } from "../lib/types";
import { Dialog } from "./ui";

export function TeamSwitcher({ current, teams, onChange }: {
  current?: Team | null;
  teams: Team[];
  onChange: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const name = current?.name || "我的工作空间";
  const canSwitch = teams.length > 1;
  useEffect(() => setOpen(false), [current?.id]);

  return <div className="team-switcher">
    <Dialog open={open} onOpenChange={setOpen} title="切换团队" trigger={
      <button className="team-switcher-trigger" type="button" aria-label={`切换团队：${name}`} disabled={!canSwitch}>
        <span className="team-switcher-avatar" aria-hidden="true"><Users size={18}/></span>
        <span className="team-switcher-copy">
          <strong className="team-switcher-name" title={name}>{name}</strong>
          <small>{current ? "当前团队" : "工作空间"}</small>
        </span>
        {canSwitch && <ChevronRight size={14} className="team-switcher-chevron" aria-hidden="true"/>}
      </button>
    }>
      <ul className="team-choice-list" aria-label="选择团队">
        {teams.map(team => <li key={team.id}>
          <button className="team-choice" type="button" aria-current={team.id === current?.id ? "true" : undefined}
            onClick={() => { setOpen(false); if (team.id !== current?.id) onChange(team.id); }}>
            <span title={team.name}>{team.name}</span>
            {team.id === current?.id && <Check size={16} aria-hidden="true"/>}
          </button>
        </li>)}
      </ul>
    </Dialog>
  </div>;
}
