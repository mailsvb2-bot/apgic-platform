import test from "node:test";
import assert from "node:assert/strict";
import {requireOrganizationWorkspaceIdentity,requireWorkspaceOrganization,requireWorkspaceProducts,workspacePath,organizationWorkspaceBootstrap} from "../../../packages/contracts/src/organization-workspace.ts";
import {organizationWorkspaceProxyMutation} from "./live-event-proxy-origin.ts";
const ids=Array.from({length:5},(_,i)=>"00000000-0000-4000-8000-"+String(i+1).padStart(12,"0"));
const [owner,other,org,direction,product]=ids;
test("organization workspace requires exact signed account and scoped object receipts",()=>{
 assert.equal(requireOrganizationWorkspaceIdentity(owner),owner);
 assert.equal(requireOrganizationWorkspaceIdentity(owner,organizationWorkspaceBootstrap),owner);
 assert.throws(()=>requireOrganizationWorkspaceIdentity(null,owner));
 assert.throws(()=>requireOrganizationWorkspaceIdentity(other,owner));
 const o={id:org,name:"Organization",status:"ACTIVE",directions:[{id:direction,organization_id:org,name:"Direction",direction_type:"SERVICE",status:"ACTIVE"}]};
 assert.deepEqual(requireWorkspaceOrganization(o,org),o);
 assert.throws(()=>requireWorkspaceOrganization({...o,directions:[{...o.directions[0],organization_id:other}]},org));
 const p={id:product,name:"Product",status:"DRAFT",owner_type:"ORGANIZATION",owner_id:org,commercial_owner_ref:"organization/"+org,organization_direction_id:direction,author_refs:["identity/"+owner],revenue_beneficiary_ref:"identity/"+owner};
 assert.deepEqual(requireWorkspaceProducts({products:[p]},org),[p]);
 assert.throws(()=>requireWorkspaceProducts({products:[{...p,owner_id:other}]},org));
 assert.throws(()=>requireWorkspaceProducts({products:[p,p]},org));
 assert.throws(()=>workspacePath(org,"products",product,"archive"));
 assert.equal(workspacePath(org,"directions",direction,"archive"),"/v1/organizations/"+org+"/directions/"+direction+"/archive/workspace-v1");
});
test("organization proxy normalizes only exact signed mutation aliases",()=>{
 for(const path of [["organizations","workspace-v1"],["organizations",org,"directions","workspace-v1"],["organizations",org,"products","workspace-v1"],["organizations",org,"directions",direction,"archive","workspace-v1"],["organizations",org,"products",product,"publish","workspace-v1"]])assert.equal(organizationWorkspaceProxyMutation("POST",path),true);
 for(const path of [["organizations",org,"products","other"],["organizations",org,"products",product,"archive","workspace-v1"],["organizations","bad","products","workspace-v1"],["organizations",org,"products",product,"publish"],["organizations",org,"products",product,"publish","workspace-v1","extra"]])assert.equal(organizationWorkspaceProxyMutation("POST",path),false);
 assert.equal(organizationWorkspaceProxyMutation("GET",["organizations","workspace-v1"]),false);
});
