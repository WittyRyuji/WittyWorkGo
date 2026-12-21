// Ambient Vite `?raw` asset module declarations for TypeScript strict checking.
declare module "*.md?raw" {
  const content: string;
  export default content;
}
