package dev.modex

internal enum class OrchestratorPresetId {
    BUGFIX,
    AUDIT,
    REFACTOR,
    RELEASE,
}

internal data class OrchestratorPreset(
    val id: OrchestratorPresetId,
    val labelEn: String,
    val labelVi: String,
    val goalEn: String,
    val goalVi: String,
    val includePlanner: Boolean,
    val includeDeployer: Boolean,
) {
    fun label(isVietnamese: Boolean): String = if (isVietnamese) labelVi else labelEn
    fun goal(isVietnamese: Boolean): String = if (isVietnamese) goalVi else goalEn
}

internal val ORCHESTRATOR_PRESETS: List<OrchestratorPreset> = listOf(
    OrchestratorPreset(
        id = OrchestratorPresetId.BUGFIX,
        labelEn = "Bugfix",
        labelVi = "Sửa lỗi",
        goalEn = "Reproduce the bug, identify the root cause, implement the minimal fix with regression tests, and verify.",
        goalVi = "Tái hiện lỗi, xác định nguyên nhân gốc, sửa tối thiểu kèm test hồi quy và kiểm chứng.",
        includePlanner = true,
        includeDeployer = false,
    ),
    OrchestratorPreset(
        id = OrchestratorPresetId.AUDIT,
        labelEn = "Audit",
        labelVi = "Kiểm toán",
        goalEn = "Audit the relevant code for bugs, security risks, edge cases, and regressions. Report actionable findings with evidence.",
        goalVi = "Rà soát mã nguồn liên quan để tìm lỗi, rủi ro bảo mật, edge case và hồi quy. Báo cáo phát hiện cụ thể kèm bằng chứng.",
        includePlanner = true,
        includeDeployer = false,
    ),
    OrchestratorPreset(
        id = OrchestratorPresetId.REFACTOR,
        labelEn = "Refactor",
        labelVi = "Tái cấu trúc",
        goalEn = "Refactor the target module to simplify structure and remove duplication without changing behavior. Keep tests green.",
        goalVi = "Tái cấu trúc module mục tiêu để gọn hơn và bỏ trùng lặp nhưng giữ nguyên hành vi. Đảm bảo toàn bộ test đều pass.",
        includePlanner = true,
        includeDeployer = false,
    ),
    OrchestratorPreset(
        id = OrchestratorPresetId.RELEASE,
        labelEn = "Release",
        labelVi = "Phát hành",
        goalEn = "Run final verification, update release notes and version metadata, build release artifacts, and summarize readiness.",
        goalVi = "Chạy kiểm tra cuối, cập nhật ghi chú phát hành và phiên bản, build bản phát hành và tóm tắt mức độ sẵn sàng.",
        includePlanner = true,
        includeDeployer = true,
    ),
)
