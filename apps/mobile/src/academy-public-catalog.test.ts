import {test} from "node:test";
import assert from "node:assert/strict";
import {academyCatalogPath,requireAcademyCatalogPage,readAcademyCatalogPage,normalizeAcademyCatalogQuery} from "../../../packages/contracts/src/academy-public-catalog.ts";
const ids=Array.from({length:101},(_,i)=>"00000000-0000-0000-0000-"+String(i+1).padStart(12,"0"));
const courses=ids.map(id=>({id}));
const cursor=ids[99]+"."+"a".repeat(64);
test("Academy public catalog continuation and exact last item use canonical reads",async()=>{
 const paths:string[]=[];
 const request=async(path:string)=>{paths.push(path);return path.includes("selected")?{courses:courses.slice(100)}:path.includes("after")?{courses:courses.slice(100),after_cursor:cursor}:{courses:courses.slice(0,100),next_cursor:cursor}};
 const page=await readAcademyCatalogPage<{id:string}>(request);
 assert.equal(page.next_cursor,cursor);
 assert.deepEqual((await readAcademyCatalogPage<{id:string}>(request,{after:cursor})).courses,courses.slice(100));
 assert.deepEqual((await readAcademyCatalogPage<{id:string}>(request,{selected:ids[100]})).courses,courses.slice(100));
 assert.deepEqual(paths,[academyCatalogPath(),academyCatalogPath({after:cursor}),academyCatalogPath(),academyCatalogPath({selected:ids[100]})]);
});
test("Invalid/misbound cursor, duplicate identity and ignored exact response fail closed",async()=>{
 assert.throws(()=>academyCatalogPath({after:"bad"}));
 assert.throws(()=>academyCatalogPath({after:cursor,selected:ids[100]}));
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(0,100),next_cursor:ids[1]+"."+"a".repeat(64)}));
 assert.throws(()=>requireAcademyCatalogPage({courses:[courses[1],courses[1]]}));
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(0,100)},{after:cursor}));
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(100)},{after:cursor}));
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(100),after_cursor:ids[1]+"."+"a".repeat(64)},{after:cursor}));
 await assert.rejects(readAcademyCatalogPage(async()=>({courses:courses.slice(0,100)}),{selected:ids[100]}));
 assert.deepEqual(await readAcademyCatalogPage(async()=>({courses:courses.slice(0,100)}),{selected:ids[0]}),{courses:[courses[0]]});
});

test("shared learner search reads canonical query and preserves continuation context",async()=>{
 const term=normalizeAcademyCatalogQuery("  Психотерапия  ");assert.equal(term,"Психотерапия");
 const paths:string[]=[];const request=async(path:string)=>{paths.push(path);return path.includes("after")?{courses:courses.slice(100),after_cursor:cursor,search_query:term}:{courses:courses.slice(0,100),next_cursor:cursor,search_query:term}};
 const first=await readAcademyCatalogPage(request,{query:term});
 assert.equal(first.search_query,term);assert.equal(first.next_cursor,cursor);
 const second=await readAcademyCatalogPage(request,{query:term,after:first.next_cursor});assert.deepEqual(second.courses,courses.slice(100));
 assert.equal(new URL(paths[0],"http://local").searchParams.get("q"),term);assert.equal(new URL(paths[1],"http://local").searchParams.get("q"),term);
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(0,100)},{query:term}));
 assert.throws(()=>requireAcademyCatalogPage({courses:courses.slice(0,100),search_query:"Другое"},{query:term}));
 assert.throws(()=>normalizeAcademyCatalogQuery("x".repeat(101)));
});
