import type { Role } from "./types";

// Creator is assigned only by resource creation, regardless of the caller's level.
export const assignableRoles = (roles: Role[], belowLevel = Infinity) =>
  roles.filter(role => role.template_code !== "creator" && role.management_level < belowLevel);
