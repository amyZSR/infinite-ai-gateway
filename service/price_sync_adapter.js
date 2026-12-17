// Compiled only for a reviewed model + protocol. Model names and resolution
// labels are serialized by the host, never interpolated into executable code.
const profile = /*PROFILE*/;
const image = profile.protocol === "openai_image";
export const meta = {
  apiVersion: 1, key: profile.key, version: "1.0.0",
  name: "Task sync " + profile.key,
  author: {name: "Gateway"},
  fetchMode: "per_task", upstreams: ["new_api"],
  models: [profile.model], protocols: [profile.protocol], usageSchema: profile.schema,
};

function quantity(n, maximum) {
  if (typeof n !== "number" && !(typeof n === "string" && /^[0-9]+$/.test(n))) throw new Error("invalid quantity");
  const value = Number(n);
  if (!Number.isInteger(value) || value < 1 || value > maximum) throw new Error("quantity out of range");
  return value;
}

function normalized(req) {
  if (!req || typeof req.prompt !== "string" || !req.prompt.trim()) throw new Error("prompt is required");
  const accepted = image ? ["model","prompt","n"] : ["model","prompt","seconds","resolution"];
  if (Object.keys(req).some(function(key){return accepted.indexOf(key)<0;})) throw new Error("unsupported task parameter");
  const body = {model:profile.model, prompt:req.prompt};
  if (image) body.n = quantity(req.n === undefined ? 1 : req.n,128);
  else {
    body.seconds = quantity(req.seconds,3600);
    if (profile.schema.resolution) {
      if (profile.schema.resolution.enum.indexOf(req.resolution)<0) throw new Error("unsupported resolution");
      body.resolution = req.resolution;
    } else if (req.resolution !== undefined) throw new Error("resolution is not supported");
  }
  return body;
}

function videoUsage(body) {
  const facts = {seconds:quantity(body.seconds,3600)};
  if (profile.schema.resolution) {
    if (profile.schema.resolution.enum.indexOf(body.resolution)<0) throw new Error("missing final resolution");
    facts.resolution=body.resolution;
  }
  return facts;
}

function images(body) {
  const data = body && body.data;
  const payloads = Array.isArray(data) ? data : [data];
  let urls=0;
  let encoded=0;
  for (const part of payloads) {
    if (part && typeof part.url==="string" && part.url.trim()) urls++;
    if (part && typeof part.b64_json==="string" && part.b64_json.trim()) encoded++;
  }
  return Math.max(urls,encoded);
}

export function extractUsage(ctx) {
  const body=normalized(ctx.requestBody);
  return image ? {image_count:body.n} : videoUsage(body);
}

export function buildSubmitRequest(ctx) {
  if (!ctx.upstream || ctx.upstream.kind!=="new_api" || (ctx.upstreamModel || ctx.model)!==profile.model) throw new Error("invalid task route");
  return {method:"POST", url:ctx.baseUrl+(image?"/v1/images/generations":"/v1/videos"),
    headers:{"Content-Type":"application/json",Authorization:"Bearer "+ctx.apiKey},body:normalized(ctx.requestBody)};
}

export function parseSubmitResponse(ctx,resp) {
  const body=resp.body || {};
  if (image) {
    if (!images(body)) return {taskId:ctx.publicTaskId,taskData:body,immediate:{status:"FAILURE",reason:"no images"}};
    return {taskId:ctx.publicTaskId,taskData:body,immediate:{status:"SUCCESS",progress:"100%"}};
  }
  if (typeof body.id!=="string" || !/^[A-Za-z0-9_-]+$/.test(body.id)) throw new Error("invalid task id");
  return {taskId:body.id,taskData:body};
}

export function extractUsageOnComplete(task,result,body) {
  if (result.status!=="SUCCESS") return {};
  return image ? {image_count:quantity(images(body),128)} : videoUsage(body);
}
export function buildQueryRequest(ctx) {
  if (image) throw new Error("unexpected image query");
  return {url:ctx.baseUrl+"/v1/videos/"+encodeURIComponent(ctx.taskId),method:"GET",headers:{Authorization:"Bearer "+ctx.apiKey}};
}
export function parseTaskResult(ctx,body) {
  if (body.status==="failed" || body.status==="cancelled") return {status:"FAILURE",reason:"task failed"};
  if (body.status==="completed") return {status:"SUCCESS",progress:"100%"};
  return {status:body.status==="queued"?"QUEUED":"IN_PROGRESS"};
}
export function listArtifacts(task) {
  return !image && task.status==="SUCCESS" ? [{key:"video",type:"video"}] : [];
}
export function buildContentRequest(ctx) {
  if (image || ctx.artifactKey!=="video") throw new Error("artifact_not_found");
  return {url:ctx.baseUrl+"/v1/videos/"+encodeURIComponent(ctx.upstreamTaskId)+"/content",method:"GET",headers:{Authorization:"Bearer "+ctx.apiKey}};
}
function decode(ctx) {
  if (ctx.model!==profile.model || !ctx.body || ctx.body.kind!=="json" || ctx.operation==="edit" || ctx.operation==="remix") throw new Error("unsupported task request");
  return {kind:"submit",model:ctx.model,action:image?"text_to_image":"text_to_video",requestBody:normalized(ctx.body.value)};
}
export const protocols={};
protocols[profile.protocol]={decodeRequest:decode,render:function(ctx,task){
  if(image) return {created:task.created_at,data:task.data.data};
  return task.data;
}};
