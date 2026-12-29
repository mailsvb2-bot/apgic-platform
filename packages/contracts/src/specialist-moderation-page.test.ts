import {test} from "node:test";
import assert from "node:assert/strict";
import {moderationQueuePath,readModerationPage} from "./specialist-moderation-page.ts";
const uuid=(i:number)=>"00000000-0000-0000-0000-"+String(i).padStart(12,"0");
const rows=Array.from({length:51},(_,i)=>({id:uuid(i+1),identity_id:uuid(i+100),display_name:"Test"+i,profession_code:"PSYCHOLOGIST",profile_complete:true,review_state:"PENDING",evidence:[]}));
const anchor=rows[49].id+":1234567890000000";
test("review page preserves exact continuation from last profile",()=>{
 const data=readModerationPage({profiles:rows.slice(0,50),next_cursor:anchor});
 assert.equal(moderationQueuePath(data.next_cursor),"/v1/admin/specialists/pending?after="+encodeURIComponent(anchor));
 assert.equal(readModerationPage({profiles:rows.slice(50)},anchor).profiles[0].id,rows[50].id);
});
test("private page rejects malformed identity, cursor and duplicates",()=>{
 assert.throws(()=>readModerationPage({profiles:[rows[0],rows[0]]}));
 assert.throws(()=>readModerationPage({profiles:[{...rows[0],identity_id:"wrong"}]}));
 assert.throws(()=>readModerationPage({profiles:rows.slice(0,50),next_cursor:rows[48].id+":1234567890000000"}));
 assert.throws(()=>readModerationPage({profiles:rows.slice(0,50),next_cursor:anchor},anchor));
 assert.throws(()=>moderationQueuePath("bad"));
 assert.equal(readModerationPage({profiles:[]}).profiles.length,0);
});
