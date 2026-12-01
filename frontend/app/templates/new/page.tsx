"use client";

import { NativeSelect } from "@/components/ui/native-select";
import { Label } from "@/components/ui/label";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";

import { Suspense, useEffect, useMemo, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { useTranslations } from "next-intl";
import { KindPicker, KindRef } from "@/components/KindPicker";
import { fieldSchemaProblems } from "@/lib/field-schema";
import { resourceStarterFields } from "@/lib/resource-starters";
import { SchemaTree } from "@/components/SchemaTree";
import { FieldInspector, UIField } from "@/components/FieldInspector";
import { YamlPreview, UIModeTemplate } from "@/components/YamlPreview";
import { UserFormPreview } from "@/components/UserFormPreview";
import { EditorLayout } from "@/components/editor/EditorLayout";
import { MetaRow, TemplateMeta } from "@/components/editor/MetaRow";
import { templateNameProblem } from "@/lib/template-name";
import { InstancesToggle } from "@/components/editor/InstancesToggle";
import { BottomBar } from "@/components/editor/BottomBar";
import { TemplateValidation } from "@/components/TemplateValidation";
import { problemDetail, saveFailure } from "@/components/editor/saveError";
import { ProblemMessage, type RequestFailure } from "@/components/ProblemMessage";
import { findUnlabelledExposedField, stableStringify, useBeforeUnloadWhenDirty, useDirtyAgainstBaseline } from "@/components/editor/useDirtyGuard";
import { YamlEditor } from "@/components/YamlEditor";
import { useTemplateYamlValidation } from "@/components/editor/useTemplateYamlValidation";
import { YamlIssueList, useSaveBlockedReason } from "@/components/editor/YamlIssues";
import { validateTemplateYaml } from "@/lib/yaml-validation";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { findKindSchema, OpenAPISchemaDoc, SchemaNode } from "@/lib/openapi";

type Team = { id: string; name: string; display_name?: string };

// Sentinel used by the team <Select>. shadcn's Select disallows value="" on
// SelectItem (base-ui rejects empty strings), so the "global" option uses
// this placeholder and is mapped back to "" when submitted.
const GLOBAL_TEAM = "__global__";

function renderTeamLabel(value: unknown, teams: Team[], globalLabel: string): string {
  if (!value || value === GLOBAL_TEAM) return globalLabel;
  const team = teams.find((t) => t.id === value);
  return team?.display_name || team?.name || String(value);
}

interface EditedResource {
  id: string;
  gv: string;
  kind: string;
  name: string;          // metadata.name
  rootSchema: SchemaNode;
  fields: Record<string, UIField>;
}

// useSearchParams requires a Suspense boundary in App Router.
export default function NewTemplatePage() {
  return (
    <Suspense fallback={<LoadingFallback />}>
      <NewTemplatePageInner />
    </Suspense>
  );
}

function LoadingFallback() {
  const t = useTranslations("templates.editor");
  return <div>{t("loading")}</div>;
}

function NewTemplatePageInner() {
  const router = useRouter();
  const t = useTranslations("templates");
  const searchParams = useSearchParams();
  const mode = searchParams.get("mode") === "yaml" ? "yaml" : "ui";
  // Switching mode unmounts the inner editor and discards its state, so ask
  // first when there are unsaved edits (and warn on tab close / reload).
  const [dirty, setDirty] = useState(false);
  useBeforeUnloadWhenDirty(dirty, t("editor.leaveLosesEdits"));

  function switchMode(next: string) {
    if (next === mode) return;
    if (dirty && !window.confirm(t("editor.switchModeLosesEdits"))) return;
    setDirty(false);
    const params = new URLSearchParams(searchParams);
    params.set("mode", next);
    router.replace(`/templates/new?${params.toString()}`);
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <h1 className="text-xl font-bold">{t("editor.newTitle")}</h1>
        <Tabs value={mode} onValueChange={switchMode}>
          <TabsList>
            <TabsTrigger value="ui">{t("editor.uiMode")}</TabsTrigger>
            <TabsTrigger value="yaml">{t("editor.yamlMode")}</TabsTrigger>
          </TabsList>
        </Tabs>
      </div>
      {mode === "yaml" ? (
        <YamlModeNew dirty={dirty} onDirty={setDirty} />
      ) : (
        <UIModeNew dirty={dirty} onDirty={setDirty} />
      )}
    </div>
  );
}

// `dirty` comes back down so each mode's BottomBar can show it (#146).
type ModeProps = { dirty: boolean; onDirty: (dirty: boolean) => void };

function UIModeNew({ dirty, onDirty }: ModeProps) {
  const router = useRouter();
  const t = useTranslations("templates.editor");
  const [loaded, setLoaded] = useState(false);
  const [clusters, setClusters] = useState<Array<{ name: string }>>([]);
  const [cluster, setCluster] = useState<string>("");
  const [teams, setTeams] = useState<Team[]>([]);
  const [owningTeamId, setOwningTeamId] = useState<string>("");
  const [resources, setResources] = useState<EditedResource[]>([]);
  const [active, setActive] = useState<{ resIdx: number; path: string; node: SchemaNode } | null>(null);
  // Counts selections rather than tracking which field is selected: on a narrow
  // viewport the layout uses it to surface the inspector, and re-picking the
  // field already open still has to take the reader there.
  const [selectionEvent, setSelectionEvent] = useState(0);
  const selectField = (resIdx: number, path: string, node: SchemaNode) => {
    setActive({ resIdx, path, node });
    setSelectionEvent((n) => n + 1);
  };
  const [meta, setMeta] = useState<TemplateMeta>({ name: "", tags: [] });
  const [instances, setInstances] = useState<UIModeTemplate["instances"]>(undefined);
  const [saving, setSaving] = useState(false);
  const [publishing, setPublishing] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const [cRes, tRes] = await Promise.all([
          fetch("/api/v1/clusters"),
          fetch("/api/v1/teams"),
        ]);
        if (cRes.ok) {
          const d = await cRes.json() as { clusters: Array<{ name: string }> };
          setClusters(d.clusters);
          const remembered = typeof window !== "undefined"
            ? window.sessionStorage.getItem("kbp:editor-cluster")
            : null;
          const pick = remembered && d.clusters.some((c) => c.name === remembered)
            ? remembered
            : d.clusters[0]?.name;
          if (pick) setCluster(pick);
        }
        if (tRes.ok) {
          const d = await tRes.json() as { teams: Team[] };
          setTeams(d.teams ?? []);
        }
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e));
      } finally {
        setLoaded(true);
      }
    })();
  }, []);

  const touch = () => onDirty(true);
  // Everything a save sends, so undoing an edit clears the mark (#274). The
  // schemas are left out: they are fetched, not edited. A display name typed
  // and cleared again is "" rather than absent, which a save treats the same.
  const snapshot = useMemo(
    () =>
      stableStringify({
        meta: { name: meta.name, display_name: meta.display_name ?? "", tags: meta.tags },
        owningTeamId,
        instances: instances ?? "",
        resources: resources.map(({ gv, kind, name, fields }) => ({ gv, kind, name, fields })),
      }),
    [meta, owningTeamId, instances, resources],
  );
  const markSaved = useDirtyAgainstBaseline(snapshot, dirty, onDirty);

  // A refused request, kept with its body for ProblemMessage (#6). `err` stays
  // for what this page says itself — a missing label, a schema it could not find.
  const [failure, setFailure] = useState<RequestFailure | null>(null);
  const tProblem = useTranslations("problem");

  async function addKind(k: KindRef) {
    setFailure(null);
    const res = await fetch(`/api/v1/clusters/${encodeURIComponent(cluster)}/openapi/${k.gv}`);
    if (!res.ok) {
      // Was the body as it came: a line of JSON where the sentence belongs.
      const body = await res.text().catch(() => "");
      setFailure({
        message: t("errors.schemaLoad", { kind: k.kind, detail: problemDetail(body) }),
        status: res.status,
        body,
        at: new Date().toISOString(),
        omitDetail: true,
      });
      return;
    }
    const doc = await res.json() as OpenAPISchemaDoc;
    const schema = findKindSchema(doc, k.group, k.version, k.kind);
    if (!schema) { setErr(t("schemaMissing", { kind: k.kind })); return; }
    const id = crypto.randomUUID();
    setResources(prev => {
      let number = 1;
      while (prev.some(r => r.name === `${k.kind.toLowerCase()}-${number}`)) number++;
      const name = `${k.kind.toLowerCase()}-${number}`;
      return [...prev, {
      id,
      gv: k.gv, kind: k.kind,
      name,
      rootSchema: schema,
      fields: resourceStarterFields(k.gv, k.kind, name),
    }];
    });
    touch();
  }

  function removeResource(index: number) {
    setResources(prev => prev.filter((_, i) => i !== index));
    setActive(prev => !prev || prev.resIdx === index ? null : {
      ...prev, resIdx: prev.resIdx > index ? prev.resIdx - 1 : prev.resIdx,
    });
    touch();
  }

  const uiState: UIModeTemplate = useMemo(() => ({
    ...(instances ? { instances } : {}),
    resources: resources.map(r => ({
      apiVersion: r.gv.includes("/") ? r.gv : (r.gv === "v1" ? "v1" : r.gv),
      kind: r.kind,
      name: r.name,
      fields: r.fields as unknown as Record<string, unknown>,
    })),
  }), [instances, resources]);

  // A name the API refuses keeps save off, with the reason beside it (#369).
  const nameBlocked = templateNameProblem(meta.name) === "format" ? t("meta.nameInvalid") : undefined;
  const schemaProblems = fieldSchemaProblems(resources.map(r => ({ ...r, schema: r.rootSchema })));
  const canSave = schemaProblems.length === 0 && meta.name.trim().length > 0 && !nameBlocked && resources.length > 0 && !saving;
  // Plan 4 Task 7 scope: Publish is not part of the create flow; a newly
  // created template version always starts as `draft` and is published from
  // the template detail page. We expose the button disabled here so the
  // BottomBar shell stays consistent across editor pages — a later task can
  // chain save+publish.
  const canPublish = false;

  async function saveDraft() {
    if (schemaProblems.length) { setErr(t("errors.schemaTypeMismatch", { path: schemaProblems[0] })); return; }
    setErr(null);
    setFailure(null);
    // Every exposed field needs a label — it's what the end-user sees.
    const unlabelled = findUnlabelledExposedField(resources);
    if (unlabelled) { setErr(t("errors.missingLabel", { path: unlabelled })); return; }
    setSaving(true);
    try {
      // display_name is optional in MetaRow; fall back to the slug so the
      // backend's required field is satisfied when the admin leaves it blank.
      const displayName = meta.display_name?.trim() || meta.name;
      const res = await fetch("/api/v1/templates", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          name: meta.name,
          display_name: displayName,
          tags: meta.tags,
          authoring_mode: "ui",
          owning_team_id: owningTeamId || undefined,
          ui_state: uiState,
        }),
      });
      if (!res.ok) { setFailure(await saveFailure(t, res, { creating: true })); return; }
      markSaved();
      // The detail page is where the new draft gets published.
      router.push(`/templates/${encodeURIComponent(meta.name)}`);
    } finally {
      setSaving(false);
    }
  }

  if (!loaded) return <div>{t("loading")}</div>;
  if (clusters.length === 0) {
    if (failure) {
      return (
        <ProblemMessage
          message={failure.message}
          status={failure.status}
          body={failure.body}
          at={failure.at}
          omitDetail={failure.omitDetail}
        />
      );
    }
    if (err) return <div className="text-red-600 dark:text-red-400 text-sm whitespace-pre">{err}</div>;
    return <div>{t("noClusters")}</div>;
  }

  const tree = (
    <div className="space-y-4">
      <div>
        <Label htmlFor="new-schema-cluster" className="mb-2">{t("schemaCluster")}</Label>
        <NativeSelect
          id="new-schema-cluster"
          value={cluster}
          onChange={(e) => {
            setCluster(e.target.value);
            if (typeof window !== "undefined") {
              window.sessionStorage.setItem("kbp:editor-cluster", e.target.value);
            }
          }}

        >
          {clusters.map(c => <option key={c.name}>{c.name}</option>)}
        </NativeSelect>
      </div>
      <KindPicker cluster={cluster} onPick={addKind} />
      <hr />
      <div className="space-y-2">
        <h3 className="font-semibold">{t("editingNew")}</h3>
        {resources.map((r, i) => (
          <div key={r.id} className="border rounded p-2">
            <div className="mb-2 flex items-center justify-between gap-2">
              <span className="text-sm font-semibold">{r.kind}</span>
              <Button type="button" variant="ghost" className="text-destructive" disabled={saving}
                aria-label={t("removeResourceNamed", { kind: r.kind, name: r.name })}
                onClick={() => removeResource(i)}>{t("removeResource")}</Button>
            </div>
            <Label className="mb-2" htmlFor={`resource-name-${i}`}>{t("resourceName")}</Label>
            <Input
              id={`resource-name-${i}`}
              value={r.name}
              aria-label={t("resourceName")}
              onChange={e => {
                setResources(prev => prev.map((x, idx) => idx === i ? { ...x, name: e.target.value } : x));
                touch();
              }}
              className="font-mono mb-2"
            />
            <div className="text-xs text-muted-foreground mb-2">{r.gv} · {r.kind}</div>
            <SchemaTree
              schema={r.rootSchema}
              selectedPath={active?.resIdx === i ? active.path : null}
              onSelect={(p, n) => selectField(i, p, n)}
              fields={r.fields}
            />
          </div>
        ))}
      </div>
    </div>
  );

  const inspector = active ? (
    <FieldInspector
      path={active.path}
      node={active.node}
      kind={resources[active.resIdx].kind}
      resourceName={resources[active.resIdx].name}
      value={resources[active.resIdx].fields[active.path]}
      onChange={v => {
        setResources(prev => prev.map((r, i) => i === active.resIdx
          ? { ...r, fields: { ...r.fields, [active.path]: v } }
          : r
        ));
        touch();
      }}
      onClear={() => {
        setResources(prev => prev.map((r, i) => {
          if (i !== active.resIdx) return r;
          const { [active.path]: _, ...rest } = r.fields;
          return { ...r, fields: rest };
        }));
        touch();
      }}
    />
  ) : (
    <div className="text-muted-foreground text-sm">{t("pickFieldHint")}</div>
  );

  const preview = schemaProblems.length ? (
    <div className="p-3" role="alert">
      {schemaProblems.map(path => <p key={path} className="text-sm text-destructive">{t("errors.schemaTypeMismatch", { path })}</p>)}
    </div>
  ) : (
    <div className="p-3">
      <Tabs defaultValue="yaml">
        <TabsList className="mb-2">
          <TabsTrigger value="yaml">{t("previewYaml")}</TabsTrigger>
          <TabsTrigger value="form">{t("previewForm")}</TabsTrigger>
        </TabsList>
        <TabsContent value="yaml"><YamlPreview uiState={uiState} /></TabsContent>
        <TabsContent value="form"><UserFormPreview uiState={uiState} /></TabsContent>
      </Tabs>
    </div>
  );

  return (
    <div className="space-y-5">
      <MetaRow meta={meta} onChange={(m) => { setMeta(m); touch(); }} hideTeam>
      <div className="grid min-w-0 gap-2">
        <Label htmlFor="owning-team">{t("owningTeam")}</Label>
        <Select
          value={owningTeamId === "" ? GLOBAL_TEAM : owningTeamId}
          onValueChange={(v) => { setOwningTeamId(!v || v === GLOBAL_TEAM ? "" : v); touch(); }}
        >
          <SelectTrigger id="owning-team" className="w-full">
            <SelectValue>{(v) => renderTeamLabel(v, teams, t("globalTeamOption"))}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={GLOBAL_TEAM}>{t("globalTeamOption")}</SelectItem>
            {teams.map((tm) => (
              <SelectItem key={tm.id} value={tm.id}>
                {tm.display_name || tm.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      </MetaRow>
      <InstancesToggle
        multiple={instances === "multiple"}
        onChange={(m) => { setInstances(m ? "multiple" : undefined); touch(); }}
      />
      {resources.length === 0 && (
        <div className="rounded border-2 border-dashed border-primary/30 bg-accent p-3 text-sm text-accent-foreground">
          <strong>{t("getStartedLead")}</strong>{t("getStarted")}
        </div>
      )}
      <EditorLayout
        tree={tree}
        inspector={inspector}
        preview={preview}
        selectionEvent={selectionEvent}
      />
      <TemplateValidation uiState={uiState} />
      {err && <div className="text-red-600 dark:text-red-400 text-sm whitespace-pre">{err}</div>}
      {failure && (
        <ProblemMessage
          message={failure.message}
          status={failure.status}
          body={failure.body}
          at={failure.at}
          omitDetail={failure.omitDetail}
          context={[[tProblem("template"), meta.name]]}
        />
      )}
      <BottomBar
        canSave={canSave}
        dirty={dirty}
        canPublish={canPublish}
        blockedReason={nameBlocked ?? (schemaProblems.length ? t("errors.schemaTypeMismatch", { path: schemaProblems[0] }) : undefined)}
        saving={saving}
        publishing={publishing}
        onSave={saveDraft}
        onPublish={() => setPublishing(false)}
      />
    </div>
  );
}

// ?mode=yaml fallback: mirrors the legacy YAML flow from
// /templates/[name]/edit (used when name === "new"), kept inline here so the
// UI-mode refactor doesn't regress the YAML creation path.
const STARTER_RESOURCES = `apiVersion: apps/v1
kind: Deployment
metadata: { name: web }
spec:
  replicas: 1
  selector: { matchLabels: { app: web } }
  template:
    metadata: { labels: { app: web } }
    spec:
      containers:
        - name: app
          image: nginx:1.25
          ports: [{ containerPort: 80 }]
`;

const starterUiSpec = (label: string) => `fields:
  - path: Deployment[web].spec.replicas
    label: ${JSON.stringify(label)}
    type: integer
    min: 1
    max: 20
    default: 3
`;

function YamlModeNew({ dirty, onDirty }: ModeProps) {
  const router = useRouter();
  const t = useTranslations("templates.editor");
  const [meta, setMeta] = useState<TemplateMeta>({ name: "", tags: [] });
  const [teams, setTeams] = useState<Team[]>([]);
  const [owningTeamId, setOwningTeamId] = useState<string>("");
  const [resourcesYaml, setResourcesYaml] = useState(STARTER_RESOURCES);
  const [uispecYaml, setUispecYaml] = useState(() => starterUiSpec(t("starterInstanceCount")));
  const [saving, setSaving] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  // A refused save, kept with its body for ProblemMessage (#6).
  const [failure, setFailure] = useState<RequestFailure | null>(null);
  const tProblem = useTranslations("problem");

  useEffect(() => {
    (async () => {
      try {
        const tRes = await fetch("/api/v1/teams");
        if (tRes.ok) {
          const d = await tRes.json() as { teams: Team[] };
          setTeams(d.teams ?? []);
        }
      } catch (e) {
        setErr(e instanceof Error ? e.message : String(e));
      }
    })();
  }, []);

  // Errors are what the backend's ValidateSpec would refuse, so save stays off
  // with the reason beside it; warnings save and are listed (#181).
  const validation = useTemplateYamlValidation(resourcesYaml, uispecYaml);
  const saveBlockedReason = useSaveBlockedReason();
  const blockedReason = saveBlockedReason(validation);
  // A name the API refuses keeps save off, with the reason beside it (#369).
  const nameBlocked = templateNameProblem(meta.name) === "format" ? t("meta.nameInvalid") : undefined;
  const canSave = meta.name.trim().length > 0 && !nameBlocked && !saving && !blockedReason;
  const touch = () => onDirty(true);
  // Everything a save sends, so undoing an edit back to the starter clears the
  // mark (#274).
  const snapshot = useMemo(
    () =>
      stableStringify({
        meta: { name: meta.name, display_name: meta.display_name ?? "", tags: meta.tags },
        owningTeamId,
        resourcesYaml,
        uispecYaml,
      }),
    [meta, owningTeamId, resourcesYaml, uispecYaml],
  );
  const markSaved = useDirtyAgainstBaseline(snapshot, dirty, onDirty);

  async function saveDraft() {
    setErr(null);
    setFailure(null);
    // The list above is debounced; check the text actually being sent.
    const now = saveBlockedReason(validateTemplateYaml(resourcesYaml, uispecYaml));
    if (now) { setErr(now); return; }
    setSaving(true);
    try {
      const displayName = meta.display_name?.trim() || meta.name;
      const res = await fetch("/api/v1/templates", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          name: meta.name,
          display_name: displayName,
          tags: meta.tags,
          authoring_mode: "yaml",
          owning_team_id: owningTeamId || undefined,
          resources_yaml: resourcesYaml,
          ui_spec_yaml: uispecYaml,
        }),
      });
      if (!res.ok) { setFailure(await saveFailure(t, res, { creating: true })); return; }
      markSaved();
      // The detail page is where the new draft gets published.
      router.push(`/templates/${encodeURIComponent(meta.name)}`);
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="space-y-5">
      <MetaRow meta={meta} onChange={(m) => { setMeta(m); touch(); }} hideTeam>
      <div className="grid min-w-0 gap-2">
        <Label htmlFor="owning-team">{t("owningTeam")}</Label>
        <Select
          value={owningTeamId === "" ? GLOBAL_TEAM : owningTeamId}
          onValueChange={(v) => { setOwningTeamId(!v || v === GLOBAL_TEAM ? "" : v); touch(); }}
        >
          <SelectTrigger id="owning-team" className="w-full">
            <SelectValue>{(v) => renderTeamLabel(v, teams, t("globalTeamOption"))}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={GLOBAL_TEAM}>{t("globalTeamOption")}</SelectItem>
            {teams.map((tm) => (
              <SelectItem key={tm.id} value={tm.id}>
                {tm.display_name || tm.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      </MetaRow>
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <YamlEditor label="resources.yaml" value={resourcesYaml} issues={validation.resources} onChange={(v) => { setResourcesYaml(v); touch(); }} />
        <YamlEditor label="ui-spec.yaml" value={uispecYaml} issues={validation.uiSpec} onChange={(v) => { setUispecYaml(v); touch(); }} />
      </div>
      <YamlIssueList validation={validation} />
      <TemplateValidation resourcesYaml={resourcesYaml} uiSpecYaml={uispecYaml} />
      <details className="rounded-md border bg-card p-3" open>
        <summary className="cursor-pointer text-sm font-semibold">{t("userFormPreview")}</summary>
        <div className="mt-3">
          <UserFormPreview uiSpecYaml={uispecYaml} />
        </div>
      </details>
      {err && <div className="text-red-600 dark:text-red-400 text-sm whitespace-pre">{err}</div>}
      {failure && (
        <ProblemMessage
          message={failure.message}
          status={failure.status}
          body={failure.body}
          at={failure.at}
          omitDetail={failure.omitDetail}
          context={[[tProblem("template"), meta.name]]}
        />
      )}
      <BottomBar
        canSave={canSave}
        dirty={dirty}
        canPublish={false}
        blockedReason={nameBlocked ?? blockedReason}
        saving={saving}
        onSave={saveDraft}
        onPublish={() => {}}
      />
    </div>
  );
}
