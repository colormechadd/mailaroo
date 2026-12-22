FROM nginxinc/nginx-unprivileged:1.27-alpine

# Replace default server config with hardened static hosting config
COPY nginx.conf /etc/nginx/conf.d/default.conf

# Copy pure static marketing site files
COPY index.html styles.css app.js /usr/share/nginx/html/
COPY assets/ /usr/share/nginx/html/assets/

EXPOSE 8080
