const uuid=/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/;
const isID=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
export const organizationWorkspaceIdentity="X-Organization-Identity";
export const organizationWorkspaceBootstrap="bootstrap";
export type WorkspaceDirection={id:string;organization_id:string;name:string;direction_type:string;status:"ACTIVE"|"ARCHIVED"};
export type WorkspaceOrganization={id:string;name:string;status:string;directions:WorkspaceDirection[]};
export type WorkspaceProduct={id:string;name:string;status:"DRAFT"|"PUBLISHED";owner_type:"ORGANIZATION";owner_id:string;commercial_owner_ref:string;author_refs:string[];revenue_beneficiary_ref:string;organization_direction_id:string;published_at?:string};
const label=(v:unknown):v is string=>typeof v==="string"&&!!v.trim();
export class OrganizationWorkspaceScopeError extends Error{status=403;constructor(){super("Сессия или организация не подтверждена.");}}
export function requireOrganizationWorkspaceIdentity(actual:string|null,expected?:string):string{
 if(!isID(actual)||expected!==undefined&&expected!==organizationWorkspaceBootstrap&&actual!==expected)throw new OrganizationWorkspaceScopeError();
 return actual;
}
export function requireWorkspaceOrganization(value:unknown,expected?:string):WorkspaceOrganization{
 const o=value as WorkspaceOrganization|null;
 if(!o||!isID(o.id)||(expected&&o.id!==expected)||!label(o.name)||!label(o.status)||!Array.isArray(o.directions))throw new OrganizationWorkspaceScopeError();
 const ids=new Set<string>();
 for(const d of o.directions){if(!d||!isID(d.id)||ids.has(d.id)||d.organization_id!==o.id||!label(d.name)||!label(d.direction_type)||!["ACTIVE","ARCHIVED"].includes(d.status))throw new OrganizationWorkspaceScopeError();ids.add(d.id);}
 return o;
}
export function requireWorkspaceOrganizations(data:unknown):WorkspaceOrganization[]{
 const list=(data as {organizations?:unknown[]}|null)?.organizations;
 if(!Array.isArray(list))throw new OrganizationWorkspaceScopeError();
 const ids=new Set<string>();
 return list.map(value=>{const org=requireWorkspaceOrganization(value);if(ids.has(org.id))throw new OrganizationWorkspaceScopeError();ids.add(org.id);return org;});
}
export function requireWorkspaceProduct(value:unknown,org:string,expected?:string):WorkspaceProduct{
 const p=value as WorkspaceProduct|null;
 if(!p||!isID(p.id)||(expected&&p.id!==expected)||p.owner_type!=="ORGANIZATION"||p.owner_id!==org||!label(p.name)||!["DRAFT","PUBLISHED"].includes(p.status)||!isID(p.organization_direction_id)||typeof p.commercial_owner_ref!=="string"||typeof p.revenue_beneficiary_ref!=="string"||!Array.isArray(p.author_refs)||p.author_refs.some(ref=>typeof ref!=="string"))throw new OrganizationWorkspaceScopeError();
 return p;
}
export function requireWorkspaceProducts(data:unknown,org:string):WorkspaceProduct[]{
 const list=(data as {products?:unknown[]}|null)?.products;if(!Array.isArray(list))throw new OrganizationWorkspaceScopeError();
 const ids=new Set<string>();return list.map(value=>{const p=requireWorkspaceProduct(value,org);if(ids.has(p.id))throw new OrganizationWorkspaceScopeError();ids.add(p.id);return p;});
}
export function workspacePath(org="",kind:"directions"|"products"|""="",item="",action:"archive"|"publish"|""=""){
 if(!org){if(kind||item||action)throw new OrganizationWorkspaceScopeError();return "/v1/organizations/workspace-v1";}
 if(!isID(org)||!kind&&(item||action)||kind&&!["directions","products"].includes(kind)||item&&!isID(item)||!!item!==!!action||action&&!(kind==="directions"&&action==="archive"||kind==="products"&&action==="publish"))throw new OrganizationWorkspaceScopeError();
 return "/v1/organizations/"+org+(kind?"/"+kind:"")+(item?"/"+item+"/"+action:"")+"/workspace-v1";
}
