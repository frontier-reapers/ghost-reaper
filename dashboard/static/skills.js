/* Arsenal catalog content is untrusted; render previews as plain text. */
const skillsState = { connection: null, workspace: "", cursor: "", selected: null, editId: null, busy: false };
const skillEl = (id) => document.getElementById(id);
const showSkillEl = (id, show) => skillEl(id).classList.toggle("hidden", !show);
const skillPath = (id) => `/api/skills/${encodeURIComponent(id)}`;
const localSkillPath = (id) => `/api/local-skills/${encodeURIComponent(id)}`;

function setSkillsError(message) {
  skillEl("skillsError").textContent = message;
  showSkillEl("skillsError", Boolean(message));
}

async function skillsAction(action) {
  if (skillsState.busy) return;
  skillsState.busy = true;
  const panel = skillEl("tab-skills");
  panel.setAttribute("aria-busy", "true");
  setSkillsError("");
  skillEl("skillsMessage").textContent = "";
  try {
    await action();
  } catch (error) {
    if (error.status === 401) await refreshSkillsConnection().catch(() => {});
    setSkillsError(error.message);
  } finally {
    panel.setAttribute("aria-busy", "false");
    skillsState.busy = false;
  }
}

async function refreshSkillsConnection() {
  const info = await fetchJSON("/api/arsenal/connection").catch((error) => {
    if (error.status === 503) return null;
    throw error;
  });
  skillsState.connection = info;
  const status = info?.connected
    ? `Connected to ${info.origin} (${info.can_publish ? "browse and publish" : "browse only"}).`
    : info ? `Not connected to ${info.origin}.` : "Arsenal is unavailable. You can still create skills locally.";
  skillEl("skillsConnectionStatus").textContent = `${status} Local workspace: ${skillsState.workspace}`;
  skillEl("skillsConnect").textContent = info?.connected ? "ENABLE ARSENAL PUBLISHING" : "CONNECT TO ARSENAL";
  showSkillEl("skillsConnect", Boolean(info && !info.can_publish));
  for (const id of ["skillsDisconnect", "skillsRefresh", "skillsCatalog"]) showSkillEl(id, Boolean(info?.connected));
  if (skillsState.selected && !skillsState.selected.local && !info?.connected) renderSkillPreview(null);
  if (skillsState.selected?.local && skillEl("skillsEditor").classList.contains("hidden")) renderSkillPreview(skillsState.selected);
  return Boolean(info?.connected);
}

async function startSkillsConsent(localId = "") {
  const { authorization_url } = await fetchJSON("/api/arsenal/connection", {
    method: "POST", body: JSON.stringify({ publish: true, local_skill: localId }),
  });
  window.location.assign(authorization_url);
}

async function loadLocalSkills() {
  const { items, workspace } = await fetchJSON("/api/local-skills");
  skillsState.workspace = workspace;
  const list = skillEl("localSkillsList");
  list.replaceChildren();
  if (!items.length) list.append(el("p", { class: "muted small", text: "Skills you create here appear in this list." }));
  for (const id of items) list.append(el("button", {
    class: "btn btn-ghost", type: "button", text: id,
    onclick: () => skillsAction(() => openLocalSkill(id)),
  }));
}

async function openLocalSkill(id) {
  const skill = await fetchJSON(localSkillPath(id));
  renderSkillPreview({ ...skill, local: true });
}

async function fetchSkillPage(append = false) {
  const query = append ? `?cursor=${encodeURIComponent(skillsState.cursor)}` : "";
  const page = await fetchJSON(`/api/skills${query}`);
  const list = skillEl("skillsList");
  if (!append) list.replaceChildren();
  const items = page.items || [];
  if (!append && !items.length) list.append(el("p", { class: "muted", text: "No skills in the Arsenal catalog yet." }));
  for (const skill of items) {
    list.append(el("div", { class: "stack-form" }, [
      el("button", {
        class: "btn btn-ghost", type: "button", text: `${skill.title || skill.id} · ${skill.id}`,
        onclick: () => skillsAction(() => openSkill(skill.id)),
      }),
      el("p", { class: "muted small", text: skill.short_description || "" }),
    ]));
  }
  skillsState.cursor = page.next_cursor || "";
  showSkillEl("skillsMore", Boolean(skillsState.cursor));
}

function renderSkillPreview(skill) {
  skillsState.selected = skill;
  showSkillEl("skillsEditor", false);
  showSkillEl("skillsDetail", true);
  skillEl("skillsDetailTitle").textContent = skill ? skill.title : "SKILL PREVIEW";
  const detail = skillEl("skillsDetail");
  detail.replaceChildren();
  if (!skill) {
    detail.append(el("p", { class: "muted", text: "Create a local skill or select a skill to preview." }));
    return;
  }
  detail.append(
    el("p", { class: "muted small", text: [skill.id, skill.category, `Display author: ${skill.author}`, ...(skill.tags || [])].filter(Boolean).join(" · ") }),
    el("p", { text: skill.short_description }),
  );
  if (skill.github_repo) detail.append(el("p", { class: "muted small", text: `Reference only (not downloaded): ${skill.github_repo}` }));
  detail.append(
    el("pre", { class: "skill-preview", text: skill.skill_body || "No Markdown instructions were supplied." }),
    el("p", { class: "muted small", text: skill.local
      ? `Saved as .agents/skills/${skill.id}/SKILL.md. New agent runs in this workspace can use it. Posting a copy to Arsenal is optional.`
      : "Skills can instruct agents to use tools. Install only instructions you trust. Only this Markdown is installed, not linked files or repositories." }),
  );
  const actions = el("div", { class: "badge-row" });
  if (skill.local) {
    if (skillsState.connection?.can_publish) actions.append(el("button", {
      type: "button", class: "btn btn-primary", text: "POST TO ARSENAL",
      onclick: () => skillsAction(async () => {
        if (!window.confirm(`Post ${skill.id} and its previewed instructions to the shared Arsenal catalog?`)) return;
        await fetchJSON(`${localSkillPath(skill.id)}/publish`, {
          method: "POST", body: JSON.stringify({ fingerprint: skill.fingerprint }),
        });
        skillEl("skillsMessage").textContent = `Posted ${skill.id} to Arsenal. Your local copy is unchanged.`;
        await fetchSkillPage();
      }),
    }));
    else if (skillsState.connection) actions.append(el("button", {
      type: "button", class: "btn btn-ghost", text: "CONNECT TO POST TO ARSENAL",
      onclick: () => skillsAction(() => startSkillsConsent(skill.id)),
    }));
    detail.append(actions);
    return;
  }
  const install = el("button", {
    type: "button", class: "btn btn-primary",
    text: skill.local_name_in_use ? "LOCAL NAME IN USE" : "INSTALL IN WORKSPACE",
    onclick: () => skillsAction(async () => {
      if (!window.confirm(`Install ${skill.id} into this agent workspace? Only continue if you trust the previewed instructions.`)) return;
      const result = await fetchJSON(`${skillPath(skill.id)}/install`, {
        method: "POST", body: JSON.stringify({ fingerprint: skill.fingerprint }),
      });
      renderSkillPreview({ ...skill, local_name_in_use: true });
      skillEl("skillsMessage").textContent = `Installed ${result.path}. Start a new agent run in this workspace to use it.`;
    }),
  });
  install.disabled = !skill.fingerprint || skill.local_name_in_use;
  actions.append(install);
  if (skillsState.connection?.can_publish) actions.append(el("button", {
    type: "button", class: "btn btn-ghost", text: "EDIT ON ARSENAL",
    onclick: () => skillsAction(() => showSkillEditor(skill)),
  }));
  detail.append(actions);
}

async function openSkill(id) {
  renderSkillPreview(await fetchJSON(skillPath(id)));
}

function showSkillEditor(skill) {
  skillsState.editId = skill?.id || null;
  skillEl("skillsDetailTitle").textContent = skill ? "EDIT ARSENAL SKILL" : "NEW LOCAL SKILL";
  skillEl("skillsEditorMode").textContent = skill
    ? "This replaces the remote entry. Arsenal only allows you to update skills your account owns. Local copies are unchanged."
    : "Save this skill to your agent workspace first. You can review and post it to Arsenal afterward.";
  skillEl("skillId").readOnly = Boolean(skill);
  for (const [id, value] of Object.entries({
    skillId: skill?.id, skillTitle: skill?.title, skillAuthor: skill?.author, skillCategory: skill?.category,
    skillDescription: skill?.short_description, skillBody: skill?.skill_body, skillGitHub: skill?.github_repo,
    skillTags: skill?.tags?.join("\n"),
  })) skillEl(id).value = value ?? "";
  skillEl("skillBody").required = !skill;
  skillEl("skillSave").textContent = skill ? "REPLACE ON ARSENAL" : "SAVE LOCALLY";
  showSkillEl("skillsDetail", false);
  showSkillEl("skillsEditor", true);
  skillEl(skill ? "skillTitle" : "skillId").focus();
}

function loadSkills({ authFailed = false, localId = "" } = {}) {
  return skillsAction(async () => {
    await loadLocalSkills();
    const connected = await refreshSkillsConnection();
    if (localId) await openLocalSkill(localId);
    if (connected) await fetchSkillPage();
    if (authFailed) setSkillsError("Arsenal authorization did not complete. Try connecting again.");
  });
}

function setupSkills() {
  skillEl("skillsConnect").addEventListener("click", () => skillsAction(() => startSkillsConsent(skillsState.selected?.local ? skillsState.selected.id : "")));
  skillEl("skillsDisconnect").addEventListener("click", () => skillsAction(async () => {
    try {
      await fetchJSON("/api/arsenal/connection", { method: "DELETE" });
    } finally {
      await refreshSkillsConnection();
    }
  }));
  skillEl("skillsRefresh").addEventListener("click", () => loadSkills());
  skillEl("skillsMore").addEventListener("click", () => skillsAction(() => fetchSkillPage(true)));
  skillEl("skillsNew").addEventListener("click", () => skillsAction(() => showSkillEditor(null)));
  skillEl("skillCancel").addEventListener("click", () => renderSkillPreview(skillsState.selected));
  skillEl("skillsEditor").addEventListener("submit", (event) => {
    event.preventDefault();
    skillsAction(async () => {
      const value = (id) => skillEl(id).value.trim();
      const edit = skillsState.editId;
      const id = edit || value("skillId");
      if (edit && !window.confirm(`Replace ${id} in the shared Arsenal catalog?`)) return;
      await fetchJSON(edit ? skillPath(id) : localSkillPath(id), {
        method: edit ? "PUT" : "POST",
        body: JSON.stringify({
          title: value("skillTitle"), author: value("skillAuthor"), category: value("skillCategory"),
          short_description: value("skillDescription"), skill_body: skillEl("skillBody").value || null,
          github_repo: value("skillGitHub") || null,
          tags: value("skillTags").split("\n").map((tag) => tag.trim()).filter(Boolean),
        }),
      });
      renderSkillPreview(null);
      if (!edit) {
        skillEl("skillsMessage").textContent = `Saved ${id} locally.`;
        await openLocalSkill(id);
        await loadLocalSkills();
        return;
      }
      skillEl("skillsMessage").textContent = `Saved ${id} to Arsenal.`;
      await openSkill(id);
      await fetchSkillPage();
    });
  });
}
