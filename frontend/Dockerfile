# Build the React app, then serve the static bundle with nginx.
# VITE_* API URLs are baked in at build time (browser-side addresses).
FROM node:20-alpine AS build
WORKDIR /app
COPY package.json package-lock.json* ./
RUN npm install --no-audit --no-fund
COPY . .
ARG VITE_USER_API=http://localhost:8081
ARG VITE_PRODUCT_API=http://localhost:8082
ARG VITE_ORDER_API=http://localhost:8083
ENV VITE_USER_API=$VITE_USER_API \
    VITE_PRODUCT_API=$VITE_PRODUCT_API \
    VITE_ORDER_API=$VITE_ORDER_API
RUN npm run build

FROM nginx:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 3000
