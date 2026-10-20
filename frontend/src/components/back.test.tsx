import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { BackLink } from "./back";

afterEach(() => vi.restoreAllMocks());

it("preserves explicit chapter, work and page destinations with real router navigation", async () => {
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  const root = createRootRoute({ component: () => <>
    <BackLink to="/project-sets/$projectSetId" params={{ projectSetId: "42" }}>返回项目集</BackLink>
    <BackLink to="/projects/$projectId" params={{ projectId: "84" }} size="sm">返回项目</BackLink>
    <BackLink to="/projects/$projectId/pages/$pageId" params={{ projectId: "84", pageId: "168" }}>返回页面</BackLink>
    <Outlet />
  </> });
  const paths = ["/projects", "/project-sets/$projectSetId", "/projects/$projectId", "/projects/$projectId/pages/$pageId"] as const;
  const router = createRouter({ routeTree: root.addChildren(paths.map(path => createRoute({
    getParentRoute: () => root, path, component: () => null,
  }))), history: createMemoryHistory({ initialEntries: ["/projects"] }), defaultHashScrollIntoView: false });
  render(<RouterProvider router={router} />);
  const work = await screen.findByRole("link", { name: "返回项目集" });
  expect(work.getAttribute("href")).toBe("/project-sets/42");
  expect(work.querySelector("svg")?.getAttribute("aria-hidden")).toBe("true");
  fireEvent.click(work);
  await waitFor(() => expect(router.state.location.pathname).toBe("/project-sets/42"));
  const chapter = screen.getByRole("link", { name: "返回项目" });
  fireEvent.click(chapter);
  await waitFor(() => expect(router.state.location.pathname).toBe("/projects/84"));
  const page = screen.getByRole("link", { name: "返回页面" });
  expect(page.getAttribute("href")).toBe("/projects/84/pages/168");
  fireEvent.click(page);
  await waitFor(() => expect(router.state.location.pathname).toBe("/projects/84/pages/168"));
});
