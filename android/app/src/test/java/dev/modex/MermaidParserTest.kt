package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MermaidParserTest {

    private fun assertValidScene(result: MermaidParseResult, expectedKind: MermaidDiagramKind): MermaidScene {
        assertTrue("Expected Success, got $result", result is MermaidParseResult.Success)
        val scene = (result as MermaidParseResult.Success).scene
        assertEquals(expectedKind, scene.kind)
        assertTrue("width must be positive finite: ${scene.width}", scene.width.isFinite() && scene.width > 0f)
        assertTrue("height must be positive finite: ${scene.height}", scene.height.isFinite() && scene.height > 0f)
        scene.groups.forEach { g ->
            assertTrue("group bounds finite: $g", g.x.isFinite() && g.y.isFinite() && g.width > 0f && g.height > 0f)
        }
        scene.lifelines.forEach { lf ->
            assertTrue("lifeline finite: $lf", lf.x.isFinite() && lf.topY.isFinite() && lf.bottomY > lf.topY)
        }
        scene.nodes.forEach { n ->
            assertTrue("node finite: $n", n.x.isFinite() && n.y.isFinite() && n.width > 0f && n.height > 0f)
        }
        scene.notes.forEach { n ->
            assertTrue("note finite: $n", n.x.isFinite() && n.y.isFinite() && n.width > 0f && n.height > 0f)
        }
        scene.edges.forEach { e ->
            assertTrue("edge has >= 2 points: $e", e.points.size >= 2)
            assertTrue("edge label coords finite: $e", e.labelX.isFinite() && e.labelY.isFinite())
            e.points.forEach { p ->
                assertTrue("edge point finite: $p", p.x.isFinite() && p.y.isFinite())
            }
        }
        return scene
    }

    @Test
    fun flowchartSupportsAllShapesAndArrows() {
        val src = """
            flowchart TD
              %% comment line
              a[Rect] --> b(Round)
              b --> c([Stadium])
              c -.->|sub| d[[Subroutine]]
              d ==> e[(Database)]
              e --- f((Circle))
              f -- check --> g{Diamond?}
              g -->|yes| h{{Hexagon}}
              g -.->|no| i[/Parallelogram/]
              h --> j>Asymmetric]
              a-->j
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.FLOWCHART)
        assertEquals(10, scene.nodes.size)
        assertEquals(10, scene.edges.size)

        val shapes = scene.nodes.associate { it.id to it.shape }
        assertEquals(MermaidNodeShape.RECT, shapes["a"])
        assertEquals(MermaidNodeShape.ROUND, shapes["b"])
        assertEquals(MermaidNodeShape.STADIUM, shapes["c"])
        assertEquals(MermaidNodeShape.SUBROUTINE, shapes["d"])
        assertEquals(MermaidNodeShape.DATABASE, shapes["e"])
        assertEquals(MermaidNodeShape.CIRCLE, shapes["f"])
        assertEquals(MermaidNodeShape.DIAMOND, shapes["g"])
        assertEquals(MermaidNodeShape.HEXAGON, shapes["h"])
        assertEquals(MermaidNodeShape.PARALLELOGRAM, shapes["i"])
        assertEquals(MermaidNodeShape.ASYMMETRIC, shapes["j"])

        assertTrue(scene.edges.any { it.stroke == MermaidStrokeStyle.DASHED && it.label == "sub" })
        assertTrue(scene.edges.any { it.stroke == MermaidStrokeStyle.THICK })
        assertTrue(scene.edges.any { it.endHead == MermaidArrowHead.NONE && it.fromId == "e" && it.toId == "f" })
        assertTrue(scene.edges.any { it.label == "check" })
        assertTrue(scene.edges.any { it.label == "yes" })
        assertTrue(scene.edges.any { it.label == "no" })
    }

    @Test
    fun flowchartSupportsDirectionsChainingFanOutAndHyphenIds() {
        val src = """
            graph LR
              auth-service & api-gateway --> core-router --> db-node
              classDef primary fill:#333,stroke:#89b4fa
              class auth-service primary
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.FLOWCHART)
        assertEquals(4, scene.nodes.size)
        assertEquals(3, scene.edges.size)
        val byId = scene.nodes.associateBy { it.id }
        assertTrue("LR layout places auth-service left of core-router", byId.getValue("auth-service").x < byId.getValue("core-router").x)
        assertTrue("LR layout places core-router left of db-node", byId.getValue("core-router").x < byId.getValue("db-node").x)

        val rl = assertValidScene(parseMermaid("flowchart RL\n  A --> B"), MermaidDiagramKind.FLOWCHART).nodes.associateBy { it.id }
        assertTrue("RL layout places A right of B", rl.getValue("A").x > rl.getValue("B").x)

        val bt = assertValidScene(parseMermaid("flowchart BT\n  A --> B"), MermaidDiagramKind.FLOWCHART).nodes.associateBy { it.id }
        assertTrue("BT layout places A below B", bt.getValue("A").y > bt.getValue("B").y)
    }

    @Test
    fun flowchartSupportsNestedSubgraphsAndQuotedLabels() {
        val src = """
            ---
            title: Sample
            ---
            %%{init: {'theme': 'dark'}}%%
            flowchart TB
              subgraph outer [Platform]
                subgraph inner ["API Tier"]
                  gw["Gateway (v2) -> edge"] --> svc["Auth<br/>Service"]
                end
                svc --> db[(Postgres)]
              end
              client[Mobile App] --> gw
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.FLOWCHART)
        assertEquals(2, scene.groups.size)
        val outer = scene.groups.first { it.id == "outer" }
        val inner = scene.groups.first { it.id == "inner" }
        assertEquals("Platform", outer.label)
        assertEquals("API Tier", inner.label)
        assertTrue("outer contains inner", outer.x <= inner.x && outer.y <= inner.y)
        assertTrue("outer wraps inner", outer.x + outer.width >= inner.x + inner.width)
        val svc = scene.nodes.first { it.id == "svc" }
        assertTrue(svc.label.contains('\n'))
        val gw = scene.nodes.first { it.id == "gw" }
        assertTrue(gw.label.contains("->"))
    }

    @Test
    fun flowchartHandlesCyclesSelfLoopsAndLongChainsSafely() {
        val cycleSrc = """
            flowchart TD
              A --> B
              B --> C
              C --> A
              B --> B
        """.trimIndent()
        val scene = assertValidScene(parseMermaid(cycleSrc), MermaidDiagramKind.FLOWCHART)
        assertEquals(3, scene.nodes.size)
        assertTrue("has back edge", scene.edges.any { it.isBackEdge })
        assertTrue("has self loop", scene.edges.any { it.isSelfLoop })

        // Iterative DFS check on maximum-length chain (no StackOverflowError)
        val sb = StringBuilder("flowchart TD\n")
        for (i in 1 until MERMAID_MAX_NODES) {
            sb.append("n").append(i).append(" --> n").append(i + 1).append('\n')
        }
        val chainScene = assertValidScene(parseMermaid(sb.toString()), MermaidDiagramKind.FLOWCHART)
        assertEquals(MERMAID_MAX_NODES, chainScene.nodes.size)
        assertEquals(MERMAID_MAX_NODES - 1, chainScene.edges.size)
    }

    @Test
    fun sequenceDiagramSupportsActorsMessagesActivationsNotesAndFrames() {
        val src = """
            sequenceDiagram
              autonumber
              actor U as User
              participant A as API
              participant C as Cache
              U->>+A: POST /login https://example.com:8443
              A->>A: Validate payload
              alt cache hit
                A->>C: GET session
                C-->>A: hit
              else cache miss
                loop retry 2x
                  A-)C: warm async
                end
                A-xC: evict stale
              end
              opt audit enabled
                Note right of A: Write audit event
              end
              par notify
                A-->>-U: 200 OK
              and log
                Note over U,A: Complete
              end
              critical lock
                A->>C: acquire
              option timeout
                C--xA: abort
              end
              break fatal
                A--xU: 500
              end
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.SEQUENCE)
        assertEquals(3, scene.nodes.size)
        assertEquals(3, scene.lifelines.size)
        assertEquals(MermaidNodeShape.ACTOR, scene.nodes.first { it.id == "U" }.shape)
        assertEquals("User", scene.nodes.first { it.id == "U" }.label)
        assertTrue("has activation bars", scene.lifelines.any { it.activations.isNotEmpty() })
        assertTrue("has self loop", scene.edges.any { it.isSelfLoop })
        assertTrue("has async open arrow", scene.edges.any { it.endHead == MermaidArrowHead.OPEN })
        assertTrue("has cross arrow", scene.edges.any { it.endHead == MermaidArrowHead.CROSS })
        assertTrue("has autonumber prefix", scene.edges.any { it.label.startsWith("1.") })
        assertTrue("has colon preserved in url", scene.edges.any { it.label.contains("8443") })
        assertEquals(2, scene.notes.size)
        assertTrue("has alt frame with else divider", scene.groups.any { it.kindLabel == "alt" && it.dividers.size == 1 })
        assertTrue("has loop frame", scene.groups.any { it.kindLabel == "loop" })
        assertTrue("has opt frame", scene.groups.any { it.kindLabel == "opt" })
        assertTrue("has par frame with and divider", scene.groups.any { it.kindLabel == "par" && it.dividers.size == 1 })
        assertTrue("has critical frame with option divider", scene.groups.any { it.kindLabel == "critical" && it.dividers.size == 1 })
        assertTrue("has break frame", scene.groups.any { it.kindLabel == "break" })
    }

    @Test
    fun stateDiagramSupportsStartEndAliasesCompositeAndStereotypes() {
        val src = """
            stateDiagram-v2
              [*] --> Idle
              Idle : Waiting for input
              state "Working hard" as Active {
                [*] --> Fetching
                state gate <<choice>>
                Fetching --> gate
                gate --> Done : ok
                gate --> [*] : fail
              }
              Idle --> Active : start
              Active --> [*] : finish
              note right of Idle : Initial state
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.STATE)
        assertEquals(1, scene.groups.size)
        assertEquals("Working hard", scene.groups.first().label)
        assertEquals(2, scene.nodes.count { it.shape == MermaidNodeShape.STATE_START })
        assertEquals(2, scene.nodes.count { it.shape == MermaidNodeShape.STATE_END })
        assertTrue(scene.nodes.any { it.id == "gate" && it.shape == MermaidNodeShape.DIAMOND })
        assertTrue(scene.nodes.any { it.id == "Idle" && it.label == "Waiting for input" })
        assertEquals(1, scene.notes.size)
        assertTrue(scene.edges.any { it.label == "start" })
        assertTrue(scene.edges.any { it.label == "finish" })
    }

    @Test
    fun classDiagramSupportsMembersStereotypesNamespacesAndRelations() {
        val src = """
            classDiagram
              namespace Domain {
                class Repository~T~ {
                  <<interface>>
                  +find(id) T
                }
                class Animal {
                  +String name
                  +speak() void
                }
                class Dog {
                  +bark() void
                }
              }
              class Collar
              class Tag
              Animal <|-- Dog : extends
              Repository~T~ <|.. Dog : implements
              Dog "1" *-- "1" Collar : wears
              Collar o-- Tag : holds
              Dog --> Animal : parent
              Dog ..> Tag : uses
              Tag : +String code
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.CLASS)
        assertEquals(1, scene.groups.size)
        val animal = scene.nodes.first { it.id == "Animal" }
        assertEquals(MermaidNodeShape.CLASS_BOX, animal.shape)
        assertEquals(listOf("+String name"), animal.fields)
        assertEquals(listOf("+speak() void"), animal.methods)
        val repo = scene.nodes.first { it.id == "Repository~T~" }
        assertEquals("«interface»", repo.stereotype)
        val tag = scene.nodes.first { it.id == "Tag" }
        assertEquals(listOf("+String code"), tag.fields)
        assertTrue(scene.edges.any { it.startHead == MermaidArrowHead.HOLLOW_TRIANGLE && it.stroke == MermaidStrokeStyle.SOLID })
        assertTrue(scene.edges.any { it.startHead == MermaidArrowHead.HOLLOW_TRIANGLE && it.stroke == MermaidStrokeStyle.DASHED })
        assertTrue(scene.edges.any { it.startHead == MermaidArrowHead.FILLED_DIAMOND && it.label.contains("wears") })
        assertTrue(scene.edges.any { it.startHead == MermaidArrowHead.HOLLOW_DIAMOND && it.label == "holds" })
        assertTrue(scene.edges.any { it.endHead == MermaidArrowHead.TRIANGLE && it.stroke == MermaidStrokeStyle.SOLID })
        assertTrue(scene.edges.any { it.endHead == MermaidArrowHead.TRIANGLE && it.stroke == MermaidStrokeStyle.DASHED })
    }

    @Test
    fun erDiagramSupportsEntitiesAttributesAndCardinalities() {
        val src = """
            erDiagram
              USER {
                uuid id PK "primary key"
                string email UK
              }
              ORDER {
                uuid id PK
                uuid user_id FK
              }
              TAG {}
              USER ||--o{ ORDER : places
              ORDER ||--|{ TAG : tagged
              USER |o..o| TAG : follows
        """.trimIndent()

        val scene = assertValidScene(parseMermaid(src), MermaidDiagramKind.ER)
        assertEquals(3, scene.nodes.size)
        assertEquals(3, scene.edges.size)
        val user = scene.nodes.first { it.id == "USER" }
        assertEquals(MermaidNodeShape.ER_ENTITY, user.shape)
        assertEquals(listOf("uuid id PK", "string email UK"), user.fields)

        val places = scene.edges.first { it.label == "places" }
        assertEquals(MermaidArrowHead.ER_ONE, places.startHead)
        assertEquals(MermaidArrowHead.ER_ZERO_OR_MANY, places.endHead)
        assertEquals(MermaidStrokeStyle.SOLID, places.stroke)

        val tagged = scene.edges.first { it.label == "tagged" }
        assertEquals(MermaidArrowHead.ER_MANY, tagged.endHead)

        val follows = scene.edges.first { it.label == "follows" }
        assertEquals(MermaidArrowHead.ER_ZERO_OR_ONE, follows.startHead)
        assertEquals(MermaidArrowHead.ER_ZERO_OR_ONE, follows.endHead)
        assertEquals(MermaidStrokeStyle.DASHED, follows.stroke)
    }

    @Test
    fun rejectsMalformedPartialStreamingAndUnsupportedDiagrams() {
        val samples = listOf(
            "",
            "   \n  ",
            "gantt\n  title Plan\n  section A\n  Task :a1, 2024-01-01, 2d",
            "pie title Pets\n  \"Dogs\" : 10\n  \"Cats\" : 5",
            "gitGraph\n  commit",
            "flowchart TD",
            "flowchart TD\n  A -->",
            "flowchart TD\n  A[Unclosed",
            "flowchart TD\n  subgraph S\n  A --> B",
            "flowchart TD\n  A --> B\n  end",
            "sequenceDiagram\n  A->>",
            "sequenceDiagram\n  alt open\n  A->>B: hi",
            "sequenceDiagram\n  else stray",
            "stateDiagram-v2\n  state Active {\n    [*] --> Run",
            "classDiagram\n  class User {\n    +id",
            "erDiagram\n  USER {\n    int id",
            "---\ntitle: unclosed\nflowchart TD\n  A --> B",
            "%%{init: {} \nflowchart TD\n  A --> B",
        )
        for (sample in samples) {
            val res = parseMermaid(sample)
            assertTrue("Expected Failure for:\n$sample\nbut got $res", res is MermaidParseResult.Failure)
        }
        assertEquals(MermaidDiagramKind.FLOWCHART, detectMermaidKind("flowchart TD\n  A -->"))
        assertNull(detectMermaidKind("pie title Pets\n  \"Dogs\" : 1"))
    }

    @Test
    fun enforcesHardSafetyCapsWithoutThrowingOrHanging() {
        // 1. Source > 32 KB
        val huge = "flowchart TD\n" + "A --> B\n".repeat((MERMAID_MAX_SOURCE_CHARS / 7) + 10)
        assertTrue(parseMermaid(huge) is MermaidParseResult.Failure)

        // 2. Lines > 600
        val manyLines = "flowchart TD\n" + "%% comment\n".repeat(MERMAID_MAX_LINES + 5) + "A --> B"
        assertTrue(parseMermaid(manyLines) is MermaidParseResult.Failure)

        // 3. Nodes > 120
        val tooManyNodes = buildString {
            appendLine("flowchart TD")
            for (i in 0..MERMAID_MAX_NODES) appendLine("n$i[Node $i]")
        }
        assertTrue(parseMermaid(tooManyNodes) is MermaidParseResult.Failure)

        // 4. Fan-out edge explosion > 300
        val left = (1..20).joinToString(" & ") { "L$it" }
        val right = (1..20).joinToString(" & ") { "R$it" }
        val explode = "flowchart TD\n  $left --> $right"
        assertTrue(parseMermaid(explode) is MermaidParseResult.Failure)

        // 5. Participants > 60
        val tooManyParticipants = buildString {
            appendLine("sequenceDiagram")
            for (i in 0..MERMAID_MAX_PARTICIPANTS) appendLine("participant P$i")
        }
        assertTrue(parseMermaid(tooManyParticipants) is MermaidParseResult.Failure)

        // 6. Nesting depth > 12
        val deepSubgraphs = buildString {
            appendLine("flowchart TD")
            repeat(MERMAID_MAX_DEPTH + 2) { appendLine("subgraph g$it") }
            appendLine("A --> B")
            repeat(MERMAID_MAX_DEPTH + 2) { appendLine("end") }
        }
        assertTrue(parseMermaid(deepSubgraphs) is MermaidParseResult.Failure)
    }

    @Test
    fun ignoresUnexpectedDeactivateAndHandlesEmptyErEntity() {
        val seq = """
            sequenceDiagram
              participant A
              participant B
              deactivate A
              A->>B: ping
        """.trimIndent()
        val seqScene = assertValidScene(parseMermaid(seq), MermaidDiagramKind.SEQUENCE)
        assertEquals(1, seqScene.edges.size)
        assertNotNull(seqScene.nodes.firstOrNull { it.id == "A" })
        assertFalse(seqScene.edges.first().isSelfLoop)
    }
}
