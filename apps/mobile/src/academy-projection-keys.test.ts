import assert from "node:assert/strict";
import {readFileSync,readdirSync} from "node:fs";
import test from "node:test";
import ts from "typescript";

// The actual native tree has two sibling protected projections. The
// account/background generation intentionally remounts BOTH, but using it
// alone as the React key duplicates "0" and opens LogBox over unrelated
// actions. Inspect the JSX bindings, not separately invented expected keys.
test("academy sibling projections have distinct stable keys for every account generation",()=>{
 const source=ts.createSourceFile("mobile-academy-client.tsx",readFileSync(new URL("./mobile-academy-client.tsx",import.meta.url),"utf8"),ts.ScriptTarget.Latest,true,ts.ScriptKind.TSX);
 const nodes=new Map<string,ts.JsxSelfClosingElement>();
 const names=new Set(["NativeAcademyAppealReview","NativeAcademyLearningNotifications"]);
 function visit(node:ts.Node){
  if(ts.isJsxSelfClosingElement(node)&&names.has(node.tagName.getText(source))){
   const name=node.tagName.getText(source);assert.ok(!nodes.has(name),"duplicate mounted projection "+name);nodes.set(name,node);
  }
  ts.forEachChild(node,visit);
 }
 visit(source);
 assert.equal(nodes.size,2,"both protected projections must remain mounted");
 const [review,notices]=[nodes.get("NativeAcademyAppealReview")!,nodes.get("NativeAcademyLearningNotifications")!];
 assert.equal(review.parent,notices.parent,"test must cover actual sibling reconciliation scope");
 function keyPrefix(node:ts.JsxSelfClosingElement){
  const attribute=node.attributes.properties.find(prop=>ts.isJsxAttribute(prop)&&prop.name.getText(source)==="key");
  assert.ok(attribute&&ts.isJsxAttribute(attribute)&&attribute.initializer&&ts.isJsxExpression(attribute.initializer),"projection key is missing");
  const expr=attribute.initializer.expression;
  assert.ok(expr&&ts.isTemplateExpression(expr),"bare common generation would duplicate sibling identity");
  assert.equal(expr.templateSpans.length,1);
  assert.equal(expr.templateSpans[0].expression.getText(source),"appealReviewGeneration","account reset must remount the projection");
  assert.equal(expr.templateSpans[0].literal.text,"");
  assert.ok(expr.head.text.length>0,"projection key namespace is missing");
  return expr.head.text;
 }
 const prefixes=[keyPrefix(review),keyPrefix(notices)];
 for(const generation of [0,1,37]){
  const keys=prefixes.map(prefix=>prefix+generation);
  assert.equal(new Set(keys).size,2,"sibling React keys must be distinct");
  assert.notDeepEqual(keys,prefixes.map(prefix=>prefix+(generation+1)),"identity reset must remount both projections");
 }
});

test("personal sibling panels retain role-specific identity keys when account changes",()=>{
 const source=ts.createSourceFile("client-personal-panel.tsx",readFileSync(new URL("./client-personal-panel.tsx",import.meta.url),"utf8"),ts.ScriptTarget.Latest,true,ts.ScriptKind.TSX);
 const scopes=new Map<string,{node:ts.JsxSelfClosingElement,prefix:string}>();
 function visit(node:ts.Node){
  if(ts.isJsxSelfClosingElement(node)&&["ClientWaitlistPanel","ClientDeletionRequest"].includes(node.tagName.getText(source))){
   const key=node.attributes.properties.find(prop=>ts.isJsxAttribute(prop)&&prop.name.getText(source)==="key");
   assert.ok(key&&ts.isJsxAttribute(key)&&key.initializer&&ts.isJsxExpression(key.initializer));
   const expr=key.initializer.expression;
   assert.ok(expr&&ts.isTemplateExpression(expr),"bare common identity would duplicate personal sibling keys");
   assert.equal(expr.templateSpans.length,1);
   assert.equal(expr.templateSpans[0].expression.getText(source),"view.identity_id","account switch must remount the protected panel");
   assert.ok(expr.head.text.length>0);
   scopes.set(node.tagName.getText(source),{node,prefix:expr.head.text});
  }ts.forEachChild(node,visit);
 }
 visit(source);
 assert.equal(scopes.size,2);
 const [waitlist,deletion]=[scopes.get("ClientWaitlistPanel")!,scopes.get("ClientDeletionRequest")!];
 assert.equal(waitlist.node.parent,deletion.node.parent);
 assert.notEqual(waitlist.prefix,deletion.prefix);
 for(const identity of ["first-owner","second-owner"]){
  const keys=[waitlist.prefix+identity,deletion.prefix+identity];assert.equal(new Set(keys).size,2);
 }
});

test("native direct JSX siblings cannot share the same explicit reconciliation key",()=>{
 const directory=new URL("./",import.meta.url);
 const duplicates:string[]=[];
 for(const file of readdirSync(directory).filter(name=>name.endsWith(".tsx"))){
  const source=ts.createSourceFile(file,readFileSync(new URL(file,directory),"utf8"),ts.ScriptTarget.Latest,true,ts.ScriptKind.TSX);
  function visit(node:ts.Node){
   if(ts.isJsxElement(node)||ts.isJsxFragment(node)){
    const seen=new Map<string,string>();
    for(const child of node.children){
     const opening=ts.isJsxElement(child)?child.openingElement:ts.isJsxSelfClosingElement(child)?child:null;
     if(!opening)continue;
     const key=opening.attributes.properties.find(prop=>ts.isJsxAttribute(prop)&&prop.name.getText(source)==="key");
     if(!key||!ts.isJsxAttribute(key)||!key.initializer)continue;
     const expression=key.initializer.getText(source),component=opening.tagName.getText(source);
     if(seen.has(expression))duplicates.push(file+": "+seen.get(expression)+" and "+component+" share "+expression);
     else seen.set(expression,component);
    }
   }ts.forEachChild(node,visit);
  }
  visit(source);
 }
 assert.deepEqual(duplicates,[],"duplicate native direct sibling reconciliation keys");
});
