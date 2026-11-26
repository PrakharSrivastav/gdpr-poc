FROM eclipse-temurin:21-jdk
WORKDIR /app
COPY gradlew settings.gradle.kts build.gradle.kts ./
COPY gradle gradle
RUN ./gradlew --no-daemon --version
COPY src src
RUN ./gradlew --no-daemon installDist
ENTRYPOINT ["/app/build/install/gdpr-poc-kotlin/bin/gdpr-poc-kotlin"]
