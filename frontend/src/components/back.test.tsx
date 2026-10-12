import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { BackButton, BackLink } from "./back";

afterEach(() => vi.restoreAllMocks());

it("preserves explicit chapter, work and page destinations with real router navigation", async () => {
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  const root = createRootRoute({ component: () => <>
    <BackLink to="/project-sets/$projectSetId" params={{ projectSetId: "42" }}>返回项目集</BackLink>
    <BackLink to="/projects/$projectId" params={{ projectId: "84" }} size="sm">返回项目</BackLink>
    <BackLink to="/projects/$projectId/files/$fileId" params={{ projectId: "84", fileId: "168" }} size="xs">返回页面</BackLink>
    <Outlet />
  </> });
  const paths = ["/projects", "/project-sets/$projectSetId", "/projects/$projectId", "/projects/$projectId/files/$fileId"] as const;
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
  expect(page.getAttribute("href")).toBe("/projects/84/files/168");
  fireEvent.click(page);
  await waitFor(() => expect(router.state.location.pathname).toBe("/projects/84/files/168"));
});

it("keeps action-based returns keyboard accessible and never submits their surrounding form", async () => {
  const onBack = vi.fn(), onSubmit = vi.fn(event => event.preventDefault());
  const view = render(<form onSubmit={onSubmit}><BackButton size="lg" onClick={onBack}>返回编辑</BackButton></form>);
  const button = screen.getByRole("button", { name: "返回编辑" });
  expect(button.getAttribute("type")).toBe("button");
  button.focus();
  await userEvent.keyboard("{Enter}");
  expect(onBack).toHaveBeenCalledOnce();
  expect(onSubmit).not.toHaveBeenCalled();
  view.rerender(<form onSubmit={onSubmit}><BackButton disabled onClick={onBack}>返回编辑</BackButton></form>);
  fireEvent.click(screen.getByRole("button", { name: "返回编辑" }));
  expect(onBack).toHaveBeenCalledOnce();
});
